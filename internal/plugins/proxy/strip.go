package proxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// maxJSONDepth is how deeply nested a body can be. It is the limit of
// encoding/json, which no response of the Management API comes near.
const maxJSONDepth = 10000

// errTooDeep is the error for a body that is nested more deeply than
// maxJSONDepth.
var errTooDeep = fmt.Errorf("not valid JSON: nested more than %d levels deep", maxJSONDepth)

// pathStep is one step of the path from the root of a body to a member: the
// name of a member, or any item of an array.
type pathStep struct {
	// The name is the name of the member, as it is in the body. It is empty for
	// an item.
	name string

	// An item is an item of an array, whatever its position.
	item bool
}

// secretMatcher reports whether the member at a path is one that responses must
// not carry. The last step of the path is the member, which is always a name. It
// must not keep the path, which stripSecrets reuses.
type secretMatcher func(path []pathStep) bool

// jsonFrame is an object or an array that stripSecrets is inside of.
type jsonFrame struct {
	// An object frame is an object, not an array.
	object bool

	// The step is how the value that the frame is currently in is reached from
	// the frame: the key of an object frame, or an item for an array frame.
	step pathStep

	// An object frame that expects a key is waiting for its next key.
	expectKey bool

	// The items are how many were written to the frame so far.
	items int
}

// strippedHeader is the header that tells the plugin which members were removed
// from a response. The proxy sets it on the answer to the plugin, and it never
// reaches the tenant.
const strippedHeader = "X-Auth0-CLI-Stripped"

// The limits on the value of the stripped header.
const (
	maxStrippedNames   = 20
	maxStrippedNameLen = 64
)

// stripSecrets returns body, which must be one JSON value, without the object
// members that isSecret matches by their path from the root of the body. The
// member is removed with its value, not set to null. Numbers are written exactly
// as they were read.
//
// It also returns the names of the members it removed, as they are written in
// the body, without duplicates and in byte order. A name is never a path and
// never a value.
//
// It reads and writes tokens and keeps the objects it is inside of on a stack of
// its own, so a deeply nested body from a remote server cannot overflow the call
// stack, and it gives up on a body nested more than maxJSONDepth levels deep. It
// returns an error for anything that is not exactly one valid JSON value, because
// a body that cannot be read cannot be checked.
func stripSecrets(body []byte, isSecret secretMatcher) ([]byte, []string, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()

	var (
		out    bytes.Buffer
		frames []jsonFrame
		done   bool

		// The path holds the steps that lead to the innermost frame, which are
		// the steps of the frames around it. The key being checked is added to it
		// for the call to isSecret.
		path []pathStep

		// The removed names are the names of the members that were skipped.
		removed = map[string]struct{}{}
	)

	// The output is never much longer than the body, so one allocation is enough.
	out.Grow(len(body))

	// The closed function marks that a value ended, so the enclosing object waits
	// for a key.
	closed := func() {
		if n := len(frames); n > 0 && frames[n-1].object {
			frames[n-1].expectKey = true
		}
	}

	// The begin function writes what comes before a value: the comma between
	// array items.
	begin := func() {
		if n := len(frames); n > 0 && !frames[n-1].object {
			if frames[n-1].items > 0 {
				out.WriteByte(',')
			}

			frames[n-1].items++
		}
	}

	for !done {
		token, err := decoder.Token()
		if err != nil {
			return nil, nil, fmt.Errorf("not valid JSON: %w", err)
		}

		switch token := token.(type) {
		case json.Delim:
			if token == '}' || token == ']' {
				out.WriteByte(byte(token))
				frames = frames[:len(frames)-1]
				path = path[:max(len(frames)-1, 0)]
				closed()
			} else {
				if len(frames) >= maxJSONDepth {
					return nil, nil, errTooDeep
				}

				begin()
				out.WriteByte(byte(token))

				if n := len(frames); n > 0 {
					path = append(path[:n-1], frames[n-1].step)
				}

				frames = append(frames, jsonFrame{
					object:    token == '{',
					expectKey: token == '{',
					step:      pathStep{item: token == '['},
				})
			}
		case string:
			if n := len(frames); n > 0 && frames[n-1].object && frames[n-1].expectKey {
				frame := &frames[n-1]

				// The frame keeps waiting for a key while the secret is skipped.
				path = append(path[:len(frames)-1], pathStep{name: token})
				if isSecret(path) {
					if err := skipValue(decoder, len(frames)); err != nil {
						return nil, nil, err
					}

					removed[token] = struct{}{}

					continue
				}

				frame.expectKey = false
				frame.step = pathStep{name: token}

				if frame.items > 0 {
					out.WriteByte(',')
				}

				frame.items++
				writeString(&out, token)
				out.WriteByte(':')

				continue
			}

			begin()
			writeString(&out, token)
			closed()
		default:
			begin()
			writeScalar(&out, token)
			closed()
		}

		done = len(frames) == 0
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, nil, errors.New("not valid JSON: data after the first value")
	}

	names := make([]string, 0, len(removed))
	for name := range removed {
		names = append(names, name)
	}

	slices.Sort(names)

	return out.Bytes(), names, nil
}

// strippedValue returns the value of the stripped header for the names that
// were removed, or an empty string when none was. The names are made safe for a
// header value, which can make two of them equal, so it sorts and removes
// duplicates again, and it lists at most maxStrippedNames of them.
func strippedValue(names []string) string {
	safe := make([]string, 0, len(names))

	for _, name := range names {
		safe = append(safe, headerSafe(name))
	}

	slices.Sort(safe)
	safe = slices.Compact(safe)

	if len(safe) > maxStrippedNames {
		safe = safe[:maxStrippedNames]
	}

	return strings.Join(safe, ",")
}

// headerSafe cuts a name to maxStrippedNameLen bytes and replaces every byte
// that is not a letter, a digit, an underscore, a dot or a hyphen by an
// underscore. An empty name becomes one underscore, so that the list has no
// empty entry.
func headerSafe(name string) string {
	name = name[:min(len(name), maxStrippedNameLen)]
	if name == "" {
		return "_"
	}

	safe := []byte(name)
	for i, c := range safe {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '.', c == '-':
		default:
			safe[i] = '_'
		}
	}

	return string(safe)
}

// skipValue reads the next value from the decoder and drops it. The value can be
// an object or an array, which are skipped by counting how deep the decoder is.
// The outer depth is how deep the value is already, for the limit.
func skipValue(decoder *json.Decoder, outer int) error {
	depth := 0

	for {
		token, err := decoder.Token()
		if err != nil {
			return fmt.Errorf("not valid JSON: %w", err)
		}

		if delim, ok := token.(json.Delim); ok {
			if delim == '{' || delim == '[' {
				depth++

				if outer+depth > maxJSONDepth {
					return errTooDeep
				}
			} else {
				depth--
			}
		}

		if depth == 0 {
			return nil
		}
	}
}

// writeString writes s as a JSON string.
func writeString(out *bytes.Buffer, s string) {
	encoded, _ := json.Marshal(s)
	out.Write(encoded)
}

// writeScalar writes a number, a boolean or null as it was read.
func writeScalar(out *bytes.Buffer, token json.Token) {
	switch token := token.(type) {
	case json.Number:
		out.WriteString(token.String())
	case bool:
		out.WriteString(strconv.FormatBool(token))
	default:
		out.WriteString("null")
	}
}
