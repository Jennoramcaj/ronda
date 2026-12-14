// Package envelope reads the framing of Sentry envelopes
// (https://develop.sentry.dev/sdk/data-model/envelopes/): the envelope
// header and, for each item, its header and raw payload. Payloads are
// never interpreted.
package envelope

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Limits bound what Parse accepts. Both values must be positive: zero
// rejects every item.
type Limits struct {
	MaxItems    int
	MaxItemSize int
}

type Envelope struct {
	Header Header
	Items  []Item
}

type Header struct {
	EventID string `json:"event_id"`
	SentAt  string `json:"sent_at"`
	SDK     struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	} `json:"sdk"`
	// Trace is the dynamic sampling context; sample_rate is a string in every
	// SDK we have seen, a number is accepted too.
	Trace struct {
		SampleRate json.RawMessage `json:"sample_rate"`
	} `json:"trace"`
	Raw json.RawMessage `json:"-"`
}

// SentTime is sent_at, when the SDK sent the envelope, or the zero time.
func (h Header) SentTime() time.Time {
	t, err := time.Parse(time.RFC3339Nano, h.SentAt)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// SampleRate is trace.sample_rate as text, "" when absent.
func (h Header) SampleRate() string {
	return strings.Trim(string(h.Trace.SampleRate), `" `)
}

type Item struct {
	Type    string
	Header  json.RawMessage
	Payload []byte
}

type Kind int

const (
	Malformed Kind = iota + 1
	TooManyItems
	ItemTooLarge
)

// Error reports why an envelope was rejected and at which byte offset.
type Error struct {
	Kind   Kind
	Offset int
	Reason string
}

func (e *Error) Error() string {
	return fmt.Sprintf("envelope: %s at byte %d", e.Reason, e.Offset)
}

func fail(kind Kind, offset int, format string, args ...any) *Error {
	return &Error{Kind: kind, Offset: offset, Reason: fmt.Sprintf(format, args...)}
}

// Parse splits data into the envelope header and its items. Payloads are
// sub-slices of data, not copies.
func Parse(data []byte, lim Limits) (*Envelope, error) {
	line, pos := nextLine(data, 0)
	env := &Envelope{}
	if err := decodeObject(line, &env.Header); err != nil {
		return nil, fail(Malformed, 0, "invalid envelope header: %v", err)
	}
	env.Header.Raw = json.RawMessage(line)

	for pos < len(data) {
		start := pos
		line, pos = nextLine(data, pos)
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		if len(env.Items) >= lim.MaxItems {
			return nil, fail(TooManyItems, start, "more than %d items", lim.MaxItems)
		}

		var h struct {
			Type   string `json:"type"`
			Length *int   `json:"length"`
		}
		if err := decodeObject(line, &h); err != nil {
			return nil, fail(Malformed, start, "invalid item header: %v", err)
		}
		if h.Type == "" {
			return nil, fail(Malformed, start, "item header without type")
		}

		var payload []byte
		if h.Length != nil {
			n := *h.Length
			switch {
			case n < 0:
				return nil, fail(Malformed, start, "negative item length %d", n)
			case n > lim.MaxItemSize:
				return nil, fail(ItemTooLarge, start, "item length %d exceeds %d", n, lim.MaxItemSize)
			case n > len(data)-pos:
				return nil, fail(Malformed, pos, "item length %d exceeds remaining %d bytes", n, len(data)-pos)
			}
			payload = data[pos : pos+n]
			pos += n
			if pos < len(data) {
				if data[pos] != '\n' {
					return nil, fail(Malformed, pos, "missing newline after item payload")
				}
				pos++
			}
		} else {
			payloadStart := pos
			payload, pos = nextLine(data, pos)
			if len(payload) > lim.MaxItemSize {
				return nil, fail(ItemTooLarge, payloadStart, "item size %d exceeds %d", len(payload), lim.MaxItemSize)
			}
		}

		env.Items = append(env.Items, Item{Type: h.Type, Header: json.RawMessage(line), Payload: payload})
	}

	return env, nil
}

// nextLine returns the bytes up to the next newline (or the end of data)
// and the position just past that newline.
func nextLine(data []byte, pos int) ([]byte, int) {
	i := bytes.IndexByte(data[pos:], '\n')
	if i < 0 {
		return data[pos:], len(data)
	}
	return data[pos : pos+i], pos + i + 1
}

// decodeObject rejects anything but a JSON object, since json.Unmarshal
// silently accepts null into a struct.
func decodeObject(line []byte, v any) error {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("not a JSON object")
	}
	return json.Unmarshal(trimmed, v)
}
