package board

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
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
