package board

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"slices"
)

// The journal (replica.json) is laid out header first:
//
//	{"id":"…","clock":N,"seen":{…},"count":M,"events":[e1,e2,…]}
//
// Every agent command is its own process (`fennec-terminal thread …`,
// `board-call`). Each board lock compares the event count with
// replica-applied.json, and each write appends events; on a real account's
// journal (26 MB, 61,000 events) decoding all of it took ~350 ms and encoding
// it again ~190 ms of every command. With the header first a lock reads only
// the header, and a write finds its object's events with a byte scan and
// appends to the bytes it read. Journals written before this layout (events
// before seen, no count) are still read, by decoding them whole.

// MarshalJSON writes the journal in the layout above. Readers that decode
// it as a struct (older builds included) ignore count.
func (s ReplicaState) MarshalJSON() ([]byte, error) {
	var events []byte
	if s.Events != nil {
		events = []byte{}
		for _, event := range s.Events {
			var err error
			if events, err = appendEvent(events, event); err != nil {
				return nil, err
			}
		}
	}
	head, err := journalHead(replicaHeader{ID: s.ID, Clock: s.Clock, Seen: s.Seen, Events: len(s.Events)})
	if err != nil {
		return nil, err
	}
	return append(append(head, journalBody(events)...), '}'), nil
}

// journalHead is the journal up to and including `"events":`.
func journalHead(h replicaHeader) ([]byte, error) {
	id, err := json.Marshal(h.ID)
	if err != nil {
		return nil, err
	}
	seen, err := json.Marshal(h.Seen)
	if err != nil {
		return nil, err
	}
	return fmt.Appendf(nil, `{"id":%s,"clock":%d,"seen":%s,"count":%d,"events":`, id, h.Clock, seen, h.Events), nil
}

// journalBody is the events array, or null for a journal without events
// (events nil).
func journalBody(events []byte) []byte {
	if events == nil {
		return []byte("null")
	}
	out := make([]byte, 0, len(events)+2)
	return append(append(append(out, '['), events...), ']')
}

// appendEvent appends one event's encoding to the comma-separated list.
func appendEvent(events []byte, event Mutation) ([]byte, error) {
	data, err := json.Marshal(event)
	if err != nil {
		return events, err
	}
	if len(events) > 0 {
		events = append(events, ',')
	}
	return append(events, data...), nil
}

// readJournalHead decodes the header of a journal in the layout above,
// reading no further than the events key. ok is false for any other
// layout; the caller then decodes the whole journal.
func readJournalHead(r io.Reader) (h replicaHeader, ok bool) {
	dec := json.NewDecoder(r)
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return h, false
	}
	for _, key := range []string{"id", "clock", "seen", "count", "events"} {
		t, err := dec.Token()
		if err != nil || t != key {
			return h, false
		}
		switch key {
		case "id":
			err = dec.Decode(&h.ID)
		case "clock":
			err = dec.Decode(&h.Clock)
		case "seen":
			err = dec.Decode(&h.Seen)
		case "count":
			err = dec.Decode(&h.Events)
		}
		if err != nil || h.Events < 0 {
			return replicaHeader{}, false
		}
	}
	if h.Seen == nil {
		h.Seen = map[string]uint64{}
	}
	return h, true
}

// splitJournal reads a journal file in the layout above without decoding
// its events: the header, and the events as written (comma separated, no
// brackets; nil for "events":null). ok is false for any other layout.
func splitJournal(data []byte) (h replicaHeader, events []byte, ok bool) {
	if h, ok = readJournalHead(bytes.NewReader(data)); !ok {
		return h, nil, false
	}
	head, err := journalHead(h)
	if err != nil || !bytes.HasPrefix(data, head) {
		return h, nil, false
	}
	rest := bytes.TrimSuffix(data[len(head):], []byte("\n"))
	if string(rest) == "null}" && h.Events == 0 {
		return h, nil, true
	}
	if len(rest) < 3 || rest[0] != '[' || !bytes.HasSuffix(rest, []byte("]}")) {
		return h, nil, false
	}
	return h, rest[1 : len(rest)-2], true
}

// journalEvents finds the events as written in a journal file already
// decoded into state, in this layout or the one before it, so a save need
// not encode them again. nil when neither layout matches the file exactly.
func journalEvents(data []byte, state ReplicaState) []byte {
	data = bytes.TrimSuffix(data, []byte("\n"))
	if state.Events == nil {
		return nil
	}
	if head, err := journalHead(replicaHeader{ID: state.ID, Clock: state.Clock, Seen: state.Seen, Events: len(state.Events)}); err == nil && bytes.HasPrefix(data, head) && bytes.HasSuffix(data, []byte("]}")) && len(data) >= len(head)+3 && data[len(head)] == '[' {
		return data[len(head)+1 : len(data)-2]
	}
	id, err := json.Marshal(state.ID)
	if err != nil {
		return nil
	}
	seen, err := json.Marshal(state.Seen)
	if err != nil {
		return nil
	}
	head := fmt.Appendf(nil, `{"id":%s,"clock":%d,"events":[`, id, state.Clock)
	tail := fmt.Appendf(nil, `],"seen":%s}`, seen)
	if len(data) >= len(head)+len(tail) && bytes.HasPrefix(data, head) && bytes.HasSuffix(data, tail) {
		return data[len(head) : len(data)-len(tail)]
	}
	return nil
}

// journalSlack is spare capacity after a journal read from disk, so the
// events a write appends extend the bytes read in place instead of copying
// all of them (26 MB on a large board) into a new array.
const journalSlack = 256 << 10

// readJournalFile reads the journal with journalSlack spare capacity.
func readJournalFile(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	data := make([]byte, 0, info.Size()+journalSlack)
	for {
		n, err := file.Read(data[len(data):cap(data)])
		data = data[:len(data)+n]
		if err == io.EOF {
			return data, nil
		}
		if err != nil {
			return nil, err
		}
		if len(data) == cap(data) {
			data = slices.Grow(data, journalSlack)
		}
	}
}

// eventSpan is where one event is in the journal's events bytes.
type eventSpan struct{ start, end int }

// journalIndex is every event's span by object, from scanEvents.
type journalIndex map[string]*[]eventSpan

// scanEvents splits the journal's events (as json.Marshal wrote them: each
// a {"clock":…,"origin":…,"object":"…","fields":{…}} object, comma
// separated) without decoding them, indexing each by its object. It counts
// brackets outside strings, so a field's contents never end an event early.
// ok is false for anything else; the caller then decodes the journal.
func scanEvents(events []byte) (index journalIndex, count int, last eventSpan, ok bool) {
	index = journalIndex{}
	objectKey := []byte(`"object":"`)
	i, n := 0, len(events)
	for i < n {
		if count > 0 {
			if events[i] != ',' {
				return nil, 0, last, false
			}
			i++
		}
		if i >= n || events[i] != '{' {
			return nil, 0, last, false
		}
		start, depth := i, 0
		var object []byte
		for i < n {
			c := events[i]
			if c == '"' {
				if depth == 1 && object == nil && bytes.HasPrefix(events[i:], objectKey) {
					value := i + len(objectKey)
					close := stringEnd(events, value-1)
					if close <= value || bytes.IndexByte(events[value:close], '\\') >= 0 {
						return nil, 0, last, false
					}
					object = events[value:close]
					i = close + 1
					continue
				}
				end := stringEnd(events, i)
				if end < 0 {
					return nil, 0, last, false
				}
				i = end + 1
				continue
			}
			switch c {
			case '{', '[':
				depth++
			case '}', ']':
				depth--
			}
			i++
			if depth == 0 {
				break
			}
		}
		if depth != 0 || object == nil {
			return nil, 0, last, false
		}
		last = eventSpan{start, i}
		if spans, found := index[string(object)]; found {
			*spans = append(*spans, last)
		} else {
			index[string(object)] = &[]eventSpan{last}
		}
		count++
	}
	return index, count, last, true
}

// stringEnd is the index of the quote closing the JSON string whose opening
// quote is at data[open]; -1 when it does not end.
func stringEnd(data []byte, open int) int {
	for j := open + 1; ; {
		k := bytes.IndexByte(data[j:], '"')
		if k < 0 {
			return -1
		}
		j += k
		backslashes := 0
		for m := j - 1; m > open && data[m] == '\\'; m-- {
			backslashes++
		}
		if backslashes%2 == 0 {
			return j
		}
		j++
	}
}

// Append-only journal log (replica.log) and derived byte-offset index
// (cache/replica.index).
//
// Once replica.json exceeds journalLogMinBaseBytes, commit writes append a
// CRC-protected record to replica.log and fsync it instead of rewriting and
// fsyncing the entire multi-megabyte replica.json. When replica.log reaches
// journalLogMaxBytes or journalLogMaxEvents, it is compacted back into
// replica.json (temp + fsync + rename + dir fsync) and then removed.
//
// replica.json remains a valid header-first JSON ReplicaState at all times,
// so older builds can still read it without error. replica.log's header names
// the exact base replica.json (id, count, clock, size); if an older build or
// external tool rewrites replica.json, replica.log no longer matches and is
// safely ignored.

const (
	journalLogMagic    = "fennec-jlog-1\n"
	journalLogRecMagic = "JREC"
	journalIndexMagic  = "fennec-jidx-1\n"
)

var (
	// Package vars so tests can exercise append-only logging and compaction
	// with small journals.
	journalLogMinBaseBytes int64 = 64 << 10
	journalLogMaxBytes     int64 = 2 << 20
	journalLogMaxEvents          = 1000
)

type journalLogBase struct {
	ID    string `json:"id"`
	Count int    `json:"count"`
	Clock uint64 `json:"clock"`
	Size  int64  `json:"size"`
}

func baseOf(h replicaHeader, size int64) journalLogBase {
	return journalLogBase{ID: h.ID, Count: h.Events, Clock: h.Clock, Size: size}
}

type journalLogRecord struct {
	Clock  uint64            `json:"clock"`
	Seen   map[string]uint64 `json:"seen,omitempty"`
	Events []Mutation        `json:"events"`
}

func encodeJournalLogHeader(base journalLogBase) ([]byte, error) {
	line, err := json.Marshal(base)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(journalLogMagic)+len(line)+1)
	out = append(out, journalLogMagic...)
	out = append(out, line...)
	out = append(out, '\n')
	return out, nil
}

func encodeJournalLogRecord(rec journalLogRecord) ([]byte, error) {
	payload, err := json.Marshal(rec)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 12+len(payload))
	copy(out[:4], journalLogRecMagic)
	binary.BigEndian.PutUint32(out[4:8], uint32(len(payload)))
	binary.BigEndian.PutUint32(out[8:12], crc32.ChecksumIEEE(payload))
	copy(out[12:], payload)
	return out, nil
}

// readJournalLogAny reads replica.log and returns its base header and every
// valid CRC-verified record. Any truncated or corrupted trailing record (e.g.
// from an interrupted crash before fsync) is ignored; validEnd is the byte
// offset right after the last valid record.
func readJournalLogAny(path string) (base journalLogBase, records []journalLogRecord, validEnd int64, fileSize int64, ok bool) {
	data, err := os.ReadFile(path)
	if err != nil || !bytes.HasPrefix(data, []byte(journalLogMagic)) {
		return base, nil, 0, 0, false
	}
	fileSize = int64(len(data))
	afterMagic := data[len(journalLogMagic):]
	nl := bytes.IndexByte(afterMagic, '\n')
	if nl < 0 {
		return base, nil, 0, 0, false
	}
	if json.Unmarshal(afterMagic[:nl], &base) != nil {
		return journalLogBase{}, nil, 0, 0, false
	}
	offset := int64(len(journalLogMagic) + nl + 1)
	validEnd = offset
	rest := data[offset:]
	for len(rest) >= 12 {
		if string(rest[:4]) != journalLogRecMagic {
			break
		}
		length := binary.BigEndian.Uint32(rest[4:8])
		wantCRC := binary.BigEndian.Uint32(rest[8:12])
		if uint64(length) > uint64(len(rest)-12) {
			break
		}
		payload := rest[12 : 12+length]
		if crc32.ChecksumIEEE(payload) != wantCRC {
			break
		}
		var rec journalLogRecord
		if json.Unmarshal(payload, &rec) != nil {
			break
		}
		records = append(records, rec)
		step := int64(12 + length)
		validEnd += step
		rest = rest[step:]
	}
	return base, records, validEnd, fileSize, true
}

// readJournalLog reads replica.log when its base header matches base.
func readJournalLog(path string, base journalLogBase) (records []journalLogRecord, validEnd int64, fileSize int64, matched bool) {
	stored, recs, validEnd, fileSize, ok := readJournalLogAny(path)
	if !ok || stored != base {
		return nil, 0, 0, false
	}
	return recs, validEnd, fileSize, true
}

// mergeJournalLogEvents merges confirmed events from a replica.log whose base
// no longer matches replica.json (e.g. an older build overwrote replica.json
// while replica.log had uncompacted events). Events already present in
// state.Events are skipped idempotently. Missing events whose (Origin, Clock)
// collided with an older build's write on the same replica are re-stamped with
// a fresh Lamport clock above state.Clock so neither side's write is lost.
func mergeJournalLogEvents(state *ReplicaState, records []journalLogRecord) int {
	if state.Seen == nil {
		state.Seen = map[string]uint64{}
	}
	existing := make(map[string]bool, len(state.Events))
	for _, ev := range state.Events {
		if raw, err := json.Marshal(ev); err == nil {
			existing[string(raw)] = true
		}
	}
	merged := 0
	for _, rec := range records {
		for _, ev := range rec.Events {
			raw, err := json.Marshal(ev)
			if err == nil && existing[string(raw)] {
				continue
			}
			if ev.Origin == state.ID && ev.Clock <= state.Seen[state.ID] {
				state.Clock++
				ev.Version = Version{Clock: state.Clock, Origin: state.ID}
				state.Seen[state.ID] = state.Clock
			} else {
				if ev.Clock > state.Seen[ev.Origin] {
					state.Seen[ev.Origin] = ev.Clock
				}
				if ev.Clock > state.Clock {
					state.Clock = ev.Clock
				}
			}
			state.Events = append(state.Events, ev)
			if raw2, err2 := json.Marshal(ev); err2 == nil {
				existing[string(raw2)] = true
			}
			merged++
		}
		for k, v := range rec.Seen {
			if v > state.Seen[k] {
				state.Seen[k] = v
			}
			if v > state.Clock {
				state.Clock = v
			}
		}
	}
	return merged
}

// appendJournalLog durably appends frame to replica.log (creating it atomically
// with base's header when logExists is false, or truncating any partial
// unconfirmed tail before appending and fsyncing when logExists is true).
func appendJournalLog(path string, base journalLogBase, logExists bool, validEnd int64, fileSize int64, frame []byte) (int64, error) {
	if !logExists {
		hdr, err := encodeJournalLogHeader(base)
		if err != nil {
			return 0, err
		}
		if err := writeFileRaw(path, hdr, frame); err != nil {
			return 0, err
		}
		return int64(len(hdr) + len(frame)), nil
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0600)
	if err != nil {
		return 0, err
	}
	if fileSize > validEnd {
		if err := file.Truncate(validEnd); err != nil {
			file.Close()
			return 0, err
		}
	}
	if _, err := file.Seek(validEnd, io.SeekStart); err != nil {
		file.Close()
		return 0, err
	}
	if _, err := file.Write(frame); err != nil {
		file.Close()
		return 0, err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return 0, err
	}
	if err := file.Close(); err != nil {
		return 0, err
	}
	return validEnd + int64(len(frame)), nil
}

// readJournalHeadWithOffset reads the header of a header-first replica.json
// and returns the byte offset of the first event inside "events":[...]
// (eventsOffset < 0 when "events":null).
func readJournalHeadWithOffset(f *os.File) (h replicaHeader, eventsOffset int64, ok bool) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return h, 0, false
	}
	buf := make([]byte, 0, 16<<10)
	chunk := make([]byte, 16<<10)
	for {
		n, err := f.Read(chunk)
		if n > 0 {
			buf = append(buf, chunk[:n]...)
			if parsed, parsedOK := readJournalHead(bytes.NewReader(buf)); parsedOK {
				headBytes, herr := journalHead(parsed)
				if herr == nil && bytes.HasPrefix(buf, headBytes) {
					after := buf[len(headBytes):]
					if len(after) > 0 {
						if after[0] == '[' {
							return parsed, int64(len(headBytes) + 1), true
						}
						if bytes.HasPrefix(after, []byte("null}")) && parsed.Events == 0 {
							return parsed, -1, true
						}
						return h, 0, false
					}
				}
			}
		}
		if err == io.EOF || len(buf) >= 2<<20 {
			return h, 0, false
		}
		if err != nil {
			return h, 0, false
		}
	}
}

// writeJournalIndex writes the derived byte-offset index for a header-first
// replica.json so subsequent CLI processes can ReadAt only one object's events.
func writeJournalIndex(path string, key fileKey, eventsOffset int64, eventCount int, index journalIndex) {
	if eventsOffset < 0 || key == (fileKey{}) {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return
	}
	out := make([]byte, 0, 64<<10)
	out = append(out, journalIndexMagic...)
	out = binary.AppendVarint(out, key.size)
	out = binary.AppendVarint(out, key.mtime)
	out = binary.AppendUvarint(out, key.inode)
	out = binary.AppendUvarint(out, uint64(eventsOffset))
	out = binary.AppendUvarint(out, uint64(eventCount))
	var spanBuf []byte
	for obj, spans := range index {
		if spans == nil || len(*spans) == 0 {
			continue
		}
		spanBuf = spanBuf[:0]
		prevEnd := 0
		for _, sp := range *spans {
			if sp.start < prevEnd || sp.end < sp.start {
				return
			}
			spanBuf = binary.AppendUvarint(spanBuf, uint64(sp.start-prevEnd))
			spanBuf = binary.AppendUvarint(spanBuf, uint64(sp.end-sp.start))
			prevEnd = sp.end
		}
		out = binary.AppendUvarint(out, uint64(len(obj)))
		out = append(out, obj...)
		out = binary.AppendUvarint(out, uint64(len(*spans)))
		out = binary.AppendUvarint(out, uint64(len(spanBuf)))
		out = append(out, spanBuf...)
	}
	writeDerived(path, out)
}

// lookupJournalIndex returns object's event spans from cache/replica.index when
// the index matches replica.json's key, eventsOffset, and eventCount.
func lookupJournalIndex(path string, key fileKey, eventsOffset int64, eventCount int, object string) (spans []eventSpan, found bool, hit bool) {
	if eventsOffset < 0 || key == (fileKey{}) {
		return nil, false, false
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.HasPrefix(data, []byte(journalIndexMagic)) {
		return nil, false, false
	}
	rest := data[len(journalIndexMagic):]
	size, n := binary.Varint(rest)
	if n <= 0 || size != key.size {
		return nil, false, false
	}
	rest = rest[n:]
	mtime, n := binary.Varint(rest)
	if n <= 0 || mtime != key.mtime {
		return nil, false, false
	}
	rest = rest[n:]
	ino, n := binary.Uvarint(rest)
	if n <= 0 || ino != key.inode {
		return nil, false, false
	}
	rest = rest[n:]
	off, n := binary.Uvarint(rest)
	if n <= 0 || int64(off) != eventsOffset {
		return nil, false, false
	}
	rest = rest[n:]
	cnt, n := binary.Uvarint(rest)
	if n <= 0 || int(cnt) != eventCount {
		return nil, false, false
	}
	rest = rest[n:]
	objBytes := []byte(object)
	for len(rest) > 0 {
		nameLen, n := binary.Uvarint(rest)
		if n <= 0 || nameLen > uint64(len(rest)-n) {
			return nil, false, false
		}
		rest = rest[n:]
		name := rest[:nameLen]
		rest = rest[nameLen:]
		spanCount, n := binary.Uvarint(rest)
		if n <= 0 {
			return nil, false, false
		}
		rest = rest[n:]
		spanBytesLen, n := binary.Uvarint(rest)
		if n <= 0 || spanBytesLen > uint64(len(rest)-n) {
			return nil, false, false
		}
		rest = rest[n:]
		if !bytes.Equal(name, objBytes) {
			rest = rest[spanBytesLen:]
			continue
		}
		spanData := rest[:spanBytesLen]
		out := make([]eventSpan, 0, spanCount)
		prevEnd := 0
		for range spanCount {
			delta, n := binary.Uvarint(spanData)
			if n <= 0 {
				return nil, false, false
			}
			spanData = spanData[n:]
			length, n := binary.Uvarint(spanData)
			if n <= 0 {
				return nil, false, false
			}
			spanData = spanData[n:]
			start := prevEnd + int(delta)
			end := start + int(length)
			out = append(out, eventSpan{start: start, end: end})
			prevEnd = end
		}
		if len(spanData) != 0 {
			return nil, false, false
		}
		return out, true, true
	}
	return nil, false, true
}

// loadJournalIndexObjects returns the set of object paths recorded in
// cache/replica.index when the index matches replica.json's key, eventsOffset,
// and eventCount.
func loadJournalIndexObjects(path string, key fileKey, eventsOffset int64, eventCount int) (map[string]bool, bool) {
	if eventsOffset < 0 || key == (fileKey{}) {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.HasPrefix(data, []byte(journalIndexMagic)) {
		return nil, false
	}
	rest := data[len(journalIndexMagic):]
	size, n := binary.Varint(rest)
	if n <= 0 || size != key.size {
		return nil, false
	}
	rest = rest[n:]
	mtime, n := binary.Varint(rest)
	if n <= 0 || mtime != key.mtime {
		return nil, false
	}
	rest = rest[n:]
	ino, n := binary.Uvarint(rest)
	if n <= 0 || ino != key.inode {
		return nil, false
	}
	rest = rest[n:]
	off, n := binary.Uvarint(rest)
	if n <= 0 || int64(off) != eventsOffset {
		return nil, false
	}
	rest = rest[n:]
	cnt, n := binary.Uvarint(rest)
	if n <= 0 || int(cnt) != eventCount {
		return nil, false
	}
	rest = rest[n:]
	objects := map[string]bool{}
	for len(rest) > 0 {
		nameLen, n := binary.Uvarint(rest)
		if n <= 0 || nameLen > uint64(len(rest)-n) {
			return nil, false
		}
		rest = rest[n:]
		name := rest[:nameLen]
		rest = rest[nameLen:]
		_, n = binary.Uvarint(rest)
		if n <= 0 {
			return nil, false
		}
		rest = rest[n:]
		spanBytesLen, n := binary.Uvarint(rest)
		if n <= 0 || spanBytesLen > uint64(len(rest)-n) {
			return nil, false
		}
		rest = rest[n:]
		rest = rest[spanBytesLen:]
		objects[string(name)] = true
	}
	return objects, true
}
