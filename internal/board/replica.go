package board

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"
)

// A mutation changes fields of one object, never overwrites a whole board.
// Versions are Lamport clocks with replica IDs as deterministic tie breakers.
type Version struct {
	Clock  uint64 `json:"clock"`
	Origin string `json:"origin"`
}
type Mutation struct {
	Version
	Object string                     `json:"object"`
	Fields map[string]json.RawMessage `json:"fields"`
}
type ReplicaState struct {
	ID     string            `json:"id"`
	Clock  uint64            `json:"clock"`
	Events []Mutation        `json:"events"`
	Seen   map[string]uint64 `json:"seen"`
}
type Exchange struct {
	Missing []MissingAttachment `json:"missing,omitempty"`
	Seen    map[string]uint64   `json:"seen"`
	Events  []Mutation          `json:"events"`
	More    bool                `json:"more,omitempty"`
	// Wait (ms, at most MaxSyncWait) asks the answering side to hold an
	// exchange that has nothing to send until its board changes, so a peer
	// hears of a change at once instead of on its next poll (FEN-193). Only
	// sent to peers that advertise CapabilityBoardWait; older ones ignore it.
	Wait int `json:"wait,omitempty"`
}

func randomID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func (s Store) replicaPath() string      { return filepath.Join(s.root(), "replica.json") }
func (s Store) replicaLogPath() string   { return filepath.Join(s.root(), "replica.log") }
func (s Store) replicaIndexPath() string { return filepath.Join(s.root(), "cache", "replica.index") }
func newer(a, b Version) bool            { return a.Clock > b.Clock || a.Clock == b.Clock && a.Origin > b.Origin }
func validObject(object string) bool {
	if object == "routing.json" || object == "local-control.json" {
		return true
	}
	parts := strings.Split(object, "/")
	if len(parts) == 3 && parts[0] == "projects" && projectID.MatchString(parts[1]) && parts[2] == "project.json" {
		return true
	}
	if len(parts) == 4 && parts[0] == "projects" && projectID.MatchString(parts[1]) && parts[2] == "requests" {
		var n int
		_, err := fmt.Sscanf(parts[3], "%d.json", &n)
		return err == nil && n > 0 && parts[3] == fmt.Sprintf("%d.json", n)
	}
	return false
}

// commit runs under the board lock. The journal is the durable source of truth;
// JSON objects are materialized views recoverable after an interrupted write.
func (s Store) commit(path string, value any) error {
	object, err := filepath.Rel(s.root(), path)
	if err != nil || !validObject(filepath.ToSlash(object)) {
		return ErrInvalid
	}
	object = filepath.ToSlash(object)
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	var next, previous map[string]json.RawMessage
	if json.Unmarshal(data, &next) != nil {
		return ErrInvalid
	}
	_ = readJSON(path, &previous)
	fields := map[string]json.RawMessage{}
	for key, v := range next {
		if !sameJSON(v, previous[key]) {
			fields[key] = v
		}
	}
	for key := range previous {
		if _, ok := next[key]; !ok {
			fields[key] = json.RawMessage("null")
		}
	}
	journal, err := s.journalFor(object)
	if err != nil {
		return err
	}
	known := journal.known
	if !known {
		fields = next
	}
	if known {
		for _, key := range []string{"messages", "runs"} {
			current, ok := fields[key]
			if !ok {
				continue
			}
			var rows, oldRows []json.RawMessage
			_ = json.Unmarshal(current, &rows)
			_ = json.Unmarshal(previous[key], &oldRows)
			oldByID := map[string]json.RawMessage{}
			for _, row := range oldRows {
				oldByID[memberID(row)] = row
			}
			deltas := []map[string]json.RawMessage{}
			for _, row := range rows {
				id := memberID(row)
				var cols, oldCols map[string]json.RawMessage
				_ = json.Unmarshal(row, &cols)
				_ = json.Unmarshal(oldByID[id], &oldCols)
				delta := map[string]json.RawMessage{}
				for col, v := range cols {
					if !sameJSON(v, oldCols[col]) {
						delta[col] = v
					}
				}
				if len(delta) > 0 {
					identity := "id"
					if key == "messages" {
						identity = "uid"
					}
					delta[identity], _ = json.Marshal(id)
					deltas = append(deltas, delta)
				}
			}
			if len(deltas) == 0 {
				delete(fields, key)
			} else {
				fields[key], _ = json.Marshal(deltas)
			}
		}
	}
	if len(fields) == 0 {
		return nil
	}
	if object == "routing.json" {
		if dev, ok := next["device"]; ok && len(dev) > 0 && string(dev) != "null" && string(dev) != `""` {
			fields["device"] = dev
		}
	}
	parts := []map[string]json.RawMessage{}
	for _, key := range []string{"messages", "runs"} {
		if value, ok := fields[key]; ok {
			var rows []json.RawMessage
			if json.Unmarshal(value, &rows) == nil {
				delete(fields, key)
				for _, row := range rows {
					array, _ := json.Marshal([]json.RawMessage{row})
					parts = append(parts, map[string]json.RawMessage{key: array})
				}
			}
		}
	}
	if len(fields) > 0 {
		parts = append([]map[string]json.RawMessage{fields}, parts...)
	}
	head := &journal.head
	var added []Mutation
	for _, part := range parts {
		head.Clock++
		added = append(added, Mutation{Version: Version{head.Clock, head.ID}, Object: object, Fields: part})
	}
	head.Seen[head.ID] = head.Clock
	if err = s.appendJournal(journal, added); err != nil {
		return err
	}
	// Every other object is already materialized: the board lock brought
	// them up to date (recoverReplica), and only this object's events were
	// added. Replaying all of them for every write took ~50 ms on a board of
	// 7,000 events, in front of every agent start (FEN-332).
	return s.materializeEvents(append(journal.object, added...), map[string]bool{object: true}, journal.head.Events+len(added))
}
func sameJSON(a, b json.RawMessage) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	if bytes.Equal(a, b) {
		return true
	}
	var av, bv any
	return json.Unmarshal(a, &av) == nil && json.Unmarshal(b, &bv) == nil && reflect.DeepEqual(av, bv)
}

type stampedField struct {
	Version
	Value json.RawMessage
}

func memberID(value json.RawMessage) string {
	var row map[string]json.RawMessage
	_ = json.Unmarshal(value, &row)
	var id string
	for _, key := range []string{"uid", "id"} {
		if json.Unmarshal(row[key], &id) == nil && id != "" {
			return id
		}
	}
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}
func (s Store) materialize(state ReplicaState) error {
	return s.materializeObjects(state, nil)
}

// materializeObjects writes the objects in only (all of them when only is
// nil) from the journal.
func (s Store) materializeObjects(state ReplicaState, only map[string]bool) error {
	if only != nil {
		if v, ok := replicas.Load(s.replicaPath()); ok {
			c := v.(cachedReplica)
			if c.syncIdx != nil && c.syncIdx.matches(len(state.Events), lastOf(state.Events)) {
				return s.materializeEvents(c.syncIdx.eventsForObjects(state.Events, only), only, len(state.Events))
			}
		}
	}
	return s.materializeEvents(state.Events, only, len(state.Events))
}

// materializeEvents writes the objects in only (all of them when only is
// nil) from events, which hold at least every event of those objects, in
// journal order; applied is how many events the whole journal has.
func (s Store) materializeEvents(events []Mutation, only map[string]bool, applied int) error {
	objects := map[string]map[string]stampedField{}
	members := map[string]map[string]map[string]stampedField{}
	births := map[string]map[string]Version{}
	for _, event := range events {
		if only != nil && !only[event.Object] {
			continue
		}
		fields := objects[event.Object]
		if fields == nil {
			fields = map[string]stampedField{}
			objects[event.Object] = fields
		}
		for key, value := range event.Fields {
			if key == "messages" || key == "runs" {
				var rows []json.RawMessage
				if json.Unmarshal(value, &rows) != nil {
					continue
				}
				bucket := event.Object + "/" + key
				if members[bucket] == nil {
					members[bucket] = map[string]map[string]stampedField{}
					births[bucket] = map[string]Version{}
				}
				for _, row := range rows {
					id := memberID(row)
					if first, ok := births[bucket][id]; !ok || newer(first, event.Version) {
						births[bucket][id] = event.Version
					}
					if members[bucket][id] == nil {
						members[bucket][id] = map[string]stampedField{}
					}
					var cols map[string]json.RawMessage
					_ = json.Unmarshal(row, &cols)
					for col, v := range cols {
						old := members[bucket][id][col]
						if newer(event.Version, old.Version) {
							members[bucket][id][col] = stampedField{event.Version, v}
						}
					}
				}
			} else {
				old := fields[key]
				if newer(event.Version, old.Version) {
					fields[key] = stampedField{event.Version, value}
				}
			}
		}
	}
	mirror := map[string]bool{}
	for object, fields := range objects {
		value := map[string]json.RawMessage{}
		path := filepath.Join(s.root(), object)
		// Fields predating the journal are retained until explicitly mutated.
		current, _ := os.ReadFile(path)
		_ = json.Unmarshal(current, &value)
		for key, field := range fields {
			if string(field.Value) == "null" {
				delete(value, key)
			} else {
				value[key] = field.Value
			}
		}
		for _, key := range []string{"messages", "runs"} {
			rows, ok := members[object+"/"+key]
			if !ok {
				continue
			}
			type ordered struct {
				ID  string
				Row map[string]json.RawMessage
				Version
			}
			list := []ordered{}
			for id, cols := range rows {
				row := map[string]json.RawMessage{}
				first := births[object+"/"+key][id]
				for col, v := range cols {
					row[col] = v.Value
				}
				if key == "messages" {
					row["uid"], _ = json.Marshal(id)
				}
				list = append(list, ordered{id, row, first})
			}
			sort.Slice(list, func(i, j int) bool {
				if list[i].Clock == list[j].Clock {
					if list[i].Origin == list[j].Origin {
						return list[i].ID < list[j].ID
					}
					return list[i].Origin < list[j].Origin
				}
				return list[i].Clock < list[j].Clock
			})
			out := []map[string]json.RawMessage{}
			for i, row := range list {
				if key == "messages" {
					row.Row["id"], _ = json.Marshal(i + 1)
				}
				out = append(out, row.Row)
			}
			value[key], _ = json.Marshal(out)
		}
		// THI-101: every commit replays the whole journal; rewriting (and
		// fsyncing, F_FULLFSYNC on macOS) every object made each board write
		// take ~0.5 s on the Mac. Only objects whose content changed are written.
		data, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			return err
		}
		if bytes.Equal(append(data, '\n'), current) {
			continue
		}
		if err := writeFile(path, data); err != nil {
			return err
		}
		if parts := strings.Split(object, "/"); len(parts) == 4 && parts[2] == "requests" {
			if err := s.queueWebhooks(parts[1], current, data); err != nil {
				log.Print("could not queue session webhooks")
			}
			mirror[parts[1]] = true
		} else if len(parts) == 3 && parts[2] == "project.json" {
			// The mirror shows the project's name, key and time zone
			// (FEN-473): a new zone renders every thread's times again.
			mirror[parts[1]] = true
		}
	}
	s.mirrorThreads(objects, mirror)
	if err := writeJSON(s.appliedPath(), applied); err != nil {
		return err
	}
	notifyChanged()
	return nil
}

// Sync is private to the paired resident channel. Contiguous per-origin batches
// avoid acknowledging gaps. Callers send all events after the peer's cursor.
const syncBatchBytes = 256 << 10

func allOriginsCaughtUp(local, peer map[string]uint64) bool {
	for origin, clock := range local {
		if clock > peer[origin] {
			return false
		}
	}
	return true
}

func (s Store) Sync(in Exchange) (Exchange, error) {
	if len(in.Events) > SyncBatch {
		return Exchange{}, ErrInvalid
	}
	unlock, err := s.lock()
	if err != nil {
		return Exchange{}, err
	}
	defer unlock()
	if err = s.seedObjects(); err != nil {
		return Exchange{}, err
	}
	// Fast path for idle / already-synced exchanges: answer from the cached
	// journal header without decoding state.Events or scanning all events.
	if len(in.Events) == 0 {
		if header, herr := s.replicaHeader(); herr == nil {
			if header.Events == 0 || (len(header.Seen) > 0 && allOriginsCaughtUp(header.Seen, in.Seen)) {
				return Exchange{Seen: maps.Clone(header.Seen), Missing: s.MissingAttachments()}, nil
			}
		} else if !errors.Is(herr, ErrNotFound) {
			return Exchange{}, herr
		}
	}
	c, exists, err := s.loadReplicaCached()
	if err != nil {
		return Exchange{}, err
	}
	var state ReplicaState
	if exists {
		state = *c.state
	} else {
		state = ReplicaState{ID: randomID(), Seen: map[string]uint64{}}
		c = cachedReplica{state: &state}
	}
	if len(in.Events) > 0 {
		sort.Slice(in.Events, func(i, j int) bool {
			if in.Events[i].Origin == in.Events[j].Origin {
				return in.Events[i].Clock < in.Events[j].Clock
			}
			return in.Events[i].Origin < in.Events[j].Origin
		})
	}
	prevEvents := len(state.Events)
	var prevApplied int
	hadApplied := readJSON(s.appliedPath(), &prevApplied) == nil && prevApplied == prevEvents
	seen := maps.Clone(state.Seen)
	clock := state.Clock
	touched := map[string]bool{}
	seenDelta := map[string]uint64{}
	var added []Mutation
	changed := false
	var currentRouting Routing
	var originDevice map[string]string
	if s.Role == "cloud" && len(in.Events) > 0 {
		hasRoutingOrControl := false
		for _, event := range in.Events {
			if event.Object == "routing.json" || event.Object == "local-control.json" {
				hasRoutingOrControl = true
				break
			}
		}
		if hasRoutingOrControl {
			currentRouting = s.Routing()
			if c.syncIdx != nil {
				originDevice = c.syncIdx.cloneOriginDevices()
			} else {
				originDevice = routingOriginDevices(state.Events)
			}
		}
	}
	for _, event := range in.Events {
		if len(event.Origin) != 32 || event.Clock == 0 || !validObject(event.Object) || len(event.Fields) == 0 {
			return Exchange{}, ErrInvalid
		}
		if event.Clock <= seen[event.Origin] {
			continue
		}
		if s.Role == "cloud" && event.Object == "routing.json" {
			if !allowCloudRoutingMutation(currentRouting, originDevice, event) {
				seen[event.Origin] = event.Clock
				seenDelta[event.Origin] = event.Clock
				if event.Clock > clock {
					clock = event.Clock
				}
				changed = true
				continue
			}
			if dev, hasDev := routingEventDevice(event); hasDev && dev != "" {
				originDevice[event.Origin] = dev
				// Accepted routing writes must outrank prior field versions or
				// materialize keeps the old Device/lease_at (COD-91).
				if event.Clock <= clock {
					event.Clock = clock + 1
				}
				currentRouting.Device = dev
				if at, ok := event.Fields["lease_at"]; ok {
					_ = json.Unmarshal(at, &currentRouting.LeaseAt)
				}
				currentRouting.Takeover = routingEventTakeover(event)
			}
		}
		if s.Role == "cloud" && event.Object == "local-control.json" {
			if currentRouting.Device != "" && originDevice[event.Origin] != currentRouting.Device {
				seen[event.Origin] = event.Clock
				seenDelta[event.Origin] = event.Clock
				if event.Clock > clock {
					clock = event.Clock
				}
				changed = true
				continue
			}
		}
		added = append(added, event)
		touched[event.Object] = true
		changed = true
		seen[event.Origin] = event.Clock
		seenDelta[event.Origin] = event.Clock
		if event.Clock > clock {
			clock = event.Clock
		}
	}
	if !exists {
		changed = true
	}
	if changed {
		nextHead := replicaHeader{
			ID:     state.ID,
			Clock:  clock,
			Seen:   seen,
			Events: prevEvents + len(added),
		}
		c, err = s.appendJournalDelta(s.replicaPath(), c, exists, nextHead, seenDelta, added)
		if err != nil {
			return Exchange{}, err
		}
		state = *c.state
		// Only re-materialize objects touched by incoming events when earlier
		// events are already applied (FEN-587: avoids O(N^2) replay on initial sync).
		if hadApplied {
			if len(touched) > 0 {
				if c.syncIdx != nil {
					err = s.materializeEvents(c.syncIdx.eventsForObjects(state.Events, touched), touched, len(state.Events))
				} else {
					err = s.materializeObjects(state, touched)
				}
			}
		} else {
			err = s.materialize(state)
		}
		if err != nil {
			return Exchange{}, err
		}
	}
	out := Exchange{Seen: maps.Clone(state.Seen), Missing: s.MissingAttachments()}
	// Each batch must cross the resident channel within one sync step;
	// larger backlogs page through More instead of one oversized request.
	if c.syncIdx != nil {
		out.Events, out.More = c.syncIdx.eventsAfter(state.Events, in.Seen, syncBatchBytes, SyncBatch)
		return out, nil
	}
	batchBytes := 0
	for _, event := range state.Events {
		if event.Clock > in.Seen[event.Origin] {
			encoded, _ := json.Marshal(event)
			if len(out.Events) > 0 && batchBytes+len(encoded) > syncBatchBytes {
				out.More = true
				break
			}
			out.Events = append(out.Events, event)
			batchBytes += len(encoded)
			if len(out.Events) == SyncBatch {
				out.More = true
				break
			}
		}
	}
	return out, nil
}

func (s Store) recoverReplica() error {
	if _, err := os.Stat(s.replicaPath()); os.IsNotExist(err) {
		recovered.Delete(s.replicaPath())
		return nil
	}
	// FEN-275: compare counts without parsing the whole journal each time.
	header, err := s.replicaHeader()
	if err != nil {
		return err
	}
	if v, ok := replicas.Load(s.replicaPath()); ok {
		c := v.(cachedReplica)
		if c.logMerged {
			state, err := s.replica()
			if err != nil {
				return err
			}
			if err := s.saveReplica(state); err != nil {
				return err
			}
			return s.materialize(state)
		}
		if c.logRedundant {
			// Every event in replica.log is confirmed present in replica.json.
			_ = os.Remove(s.replicaLogPath())
			replicas.Delete(s.replicaPath())
		}
	}
	var applied int
	if readJSON(s.appliedPath(), &applied) == nil && applied == header.Events {
		s.rememberRecovered()
		return nil
	}
	state, err := s.replica()
	if err != nil {
		return err
	}
	return s.materialize(state)
}

func (s Store) Recover() error {
	if s.isRecoveredFast() {
		return nil
	}
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	unlock()
	return nil
}

// seedObjects commits pre-journal objects once, under the board lock.
// Snapshots never overwrite a peer's fields.
func (s Store) seedObjects() error {
	header, err := s.replicaHeader()
	if err == ErrNotFound {
		header, err = replicaHeader{}, nil
	}
	if err != nil {
		return err
	}
	var lookup func(string) bool
	isKnown := func(object string) bool {
		if lookup == nil {
			lookup = s.knownObjectLookup()
		}
		return lookup(object)
	}
	return s.seedDir(filepath.Join(s.root(), "projects"), header.ID, isKnown)
}

// FEN-468: every sync exchange walked the whole projects tree, reading every
// directory, to find files the journal doesn't know. A directory whose
// identity hasn't changed since a walk found nothing unknown in it has the
// same entries (files are added, removed and replaced by rename), so only
// its subdirectories are looked at again.
type seededDir struct {
	key     fileKey
	replica string // the journal it was checked against
	dirs    []string
}

var seededDirs sync.Map // directory -> seededDir

func (s Store) seedDir(dir, replica string, isKnown func(string) bool) error {
	key, err := statKey(dir)
	if errors.Is(err, os.ErrNotExist) {
		seededDirs.Delete(dir)
		return nil
	}
	if err != nil {
		return err
	}
	if v, ok := seededDirs.Load(dir); ok && v.(seededDir).key == key && v.(seededDir).replica == replica {
		for _, sub := range v.(seededDir).dirs {
			if err := s.seedDir(sub, replica, isKnown); err != nil {
				return err
			}
		}
		return nil
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var dirs []string
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if entry.IsDir() {
			dirs = append(dirs, path)
			if err := s.seedDir(path, replica, isKnown); err != nil {
				return err
			}
			continue
		}
		object, _ := filepath.Rel(s.root(), path)
		object = filepath.ToSlash(object)
		if !validObject(object) || isKnown(object) {
			continue
		}
		var value map[string]json.RawMessage
		if err := readJSON(path, &value); err != nil {
			return err
		}
		if err := s.commit(path, value); err != nil {
			return err
		}
	}
	// Committing rewrote files here (a new directory time); and a directory
	// changed within the file system's time granularity isn't trusted yet.
	if after, err := statKey(dir); err == nil && after == key && time.Since(time.Unix(0, key.mtime)) > time.Second {
		seededDirs.Store(dir, seededDir{key: key, replica: replica, dirs: dirs})
	}
	return nil
}

// Journal returns every board mutation, including objects written before the
// journal existed. A cloud archive carries it, and importing it through Sync
// merges it without overwriting newer fields (THI-165).
func (s Store) Journal() ([]Mutation, error) {
	unlock, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	if err = s.seedObjects(); err != nil {
		return nil, err
	}
	state, err := s.replica()
	if err != nil {
		return nil, err
	}
	return state.Events, nil
}

// ValidProjectID reports whether id can name a project directory.
func ValidProjectID(id string) bool { return projectID.MatchString(id) }

// SyncBatch is the most events one Sync call accepts.
const SyncBatch = 4096

func routingEventDevice(event Mutation) (string, bool) {
	raw, ok := event.Fields["device"]
	if !ok {
		return "", false
	}
	var device string
	if json.Unmarshal(raw, &device) != nil {
		return "", true
	}
	return strings.TrimSpace(device), true
}

func routingOriginDevices(events []Mutation) map[string]string {
	out := map[string]string{}
	for _, event := range events {
		if event.Object != "routing.json" {
			continue
		}
		if dev, ok := routingEventDevice(event); ok && dev != "" {
			out[event.Origin] = dev
		}
	}
	return out
}

// allowCloudRoutingMutation enforces that once a cloud board has a routing
// owner Device, non-primary and test devices cannot overwrite routing.json
// through replication (FEN-697, FEN-1105). Ownership never transfers
// automatically when the primary Mac sleeps or its lease ages out; only an
// explicit fen takeover routing claim may change Device.
func allowCloudRoutingMutation(current Routing, originDevice map[string]string, event Mutation) bool {
	if current.Device == "" {
		return true
	}
	evDevice, hasDevice := routingEventDevice(event)
	if hasDevice && evDevice != "" && evDevice == current.Device {
		return true
	}
	if !hasDevice {
		return originDevice[event.Origin] == current.Device
	}
	if evDevice == "" {
		return false
	}
	return routingEventTakeover(event)
}

func routingEventTakeover(event Mutation) bool {
	raw, ok := event.Fields["takeover"]
	if !ok {
		return false
	}
	var on bool
	return json.Unmarshal(raw, &on) == nil && on
}
