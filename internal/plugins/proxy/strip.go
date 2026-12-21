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

// tokenError is the error for a token the decoder could not read. Since Go 1.27
// the decoder stops at the same depth as maxJSONDepth, before the checks here
// do, so its depth error becomes errTooDeep and the caller sees one error.
func tokenError(err error) error {
	var syntaxErr *json.SyntaxError

	if errors.As(err, &syntaxErr) && strings.Contains(syntaxErr.Error(), "exceeded max depth") {
		return errTooDeep
	}

	return fmt.Errorf("not valid JSON: %w", err)
}

// pathStep is one step of the path from the root of a body to a member: the
// name of a member, or any item of an array.
type pathStep struct {
	// The name is the name of the member, as it is in the body. It is empty for
	// an item.
	name string

	// An item is an item of an array, whatever its position.
	item bool

	// A descendant step only occurs in a pattern. It stands for any number of
	// steps of a path, and then for the member that the name is.
	descend bool
}

// secretTracker follows where the secret paths and the kept paths of a policy
// are in the body that stripSecrets reads. It keeps, for every object and array
// that the stripper is inside of, the set of places that every pattern has
// reached by the steps that lead to it, so a member is checked from the set of
// its parent in time in proportion to the patterns, and not to the depth of the
// member. The patterns are the secret paths followed by the kept paths.
type secretTracker struct {
	policy *Policy

	// The own sets are those of the frames, in the order of the frames: one set
	// for every pattern of the policy, the secret paths first.
	own []uint32

	// The key sets are what the own set of a frame would be for the member that it
	// is at, in the same layout. They are only valid for the member that was
	// checked last and was not removed.
	key []uint32

	// The steps are how many times a pattern was advanced by a step.
	steps int
}

// width is how many patterns the tracker follows, which is how many sets a frame
// has.
func (t *secretTracker) width() int {
	return len(t.policy.secretPaths) + len(t.policy.keptPaths)
}

// pattern returns the pattern at the index, which is a secret path for the first
// ones and a kept path for the rest.
func (t *secretTracker) pattern(index int) secretPath {
	if index < len(t.policy.secretPaths) {
		return t.policy.secretPaths[index]
	}

	return t.policy.keptPaths[index-len(t.policy.secretPaths)]
}

// advance returns the set of the pattern after a step.
func (t *secretTracker) advance(pattern int, reached uint32, actual pathStep) uint32 {
	t.steps++

	return t.pattern(pattern).advance(reached, actual)
}

// enter adds the frame of an object or an array. The parent is the index of the
// frame that holds it, or -1 for the root of the body, and it is an object or an
// array according to parentObject.
func (t *secretTracker) enter(parent int, parentObject bool) {
	width := t.width()
	base := len(t.own)

	t.own = append(t.own, make([]uint32, width)...)
	t.key = append(t.key, make([]uint32, width)...)

	own := t.own[base:]

	switch {
	case parent < 0:
		for n := range own {
			own[n] = startOfPath
		}
	case parentObject:
		// The member that the object is the value of was checked just before.
		copy(own, t.key[parent*width:(parent+1)*width])
	default:
		for n := range own {
			own[n] = t.advance(n, t.own[parent*width+n], pathStep{item: true})
		}
	}
}

// leave drops the frame that enter added last.
func (t *secretTracker) leave() {
	width := t.width()

	t.own = t.own[:len(t.own)-width]
	t.key = t.key[:len(t.key)-width]
}

// member reports whether the member of the object frame at the index, which has
// the name, is one that responses must not carry: it is secret, by its name or by
// one of the secret paths, and no kept path points at it. When it is not removed,
// the sets that the members below it start from are kept, also when it is secret
// and kept, because the members below it are checked as usual.
func (t *secretTracker) member(frame int, name string) bool {
	_, anywhere := t.policy.anywhere[foldName(name)]

	// A member that is removed has no members below it to check, so without kept
	// paths there is nothing more to work out for it.
	if anywhere && len(t.policy.keptPaths) == 0 {
		return true
	}

	var (
		width  = t.width()
		secret = anywhere
		kept   = false
	)

	// The sets of every pattern are worked out before the member is decided, so
	// that the sets of a kept member are those of the members below it.
	for n := range width {
		reached := t.own[frame*width+n]
		if reached != 0 {
			reached = t.advance(n, reached, pathStep{name: name})
		}

		t.key[frame*width+n] = reached

		if t.pattern(n).complete(reached) {
			if n < len(t.policy.secretPaths) {
				secret = true
			} else {
				kept = true
			}
		}
	}

	return secret && !kept
}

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
// members that the policy removes by their name or by their path from the root of
// the body, as Policy.isSecret reports. A member that the policy keeps stays with
// its value, and the members below it are checked as usual. The member is removed
// with its value, not set to null. Numbers are written exactly as they were read.
//
// It also returns the names of the members it removed, as they are written in
// the body, without duplicates and in byte order. A kept member is not listed. A
// name is never a path and never a value.
//
// It reads and writes tokens and keeps the objects it is inside of on a stack of
// its own, so a deeply nested body from a remote server cannot overflow the call
// stack, and it gives up on a body nested more than maxJSONDepth levels deep. It
// returns an error for anything that is not exactly one valid JSON value, because
// a body that cannot be read cannot be checked.
func stripSecrets(body []byte, policy *Policy) ([]byte, []string, error) {
	cleaned, names, _, err := stripSecretsCounting(body, policy)

	return cleaned, names, err
}

// stripSecretsCounting is stripSecrets, and it also returns how many times it
// advanced a pattern by a step, which tests use to check that the work does not
// depend on the depth of the body.
func stripSecretsCounting(body []byte, policy *Policy) ([]byte, []string, int, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()

	var (
		out    bytes.Buffer
		frames []jsonFrame
		done   bool

		// The tracker holds where the patterns of the policy are at every frame.
		tracker = secretTracker{policy: policy}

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
			return nil, nil, 0, tokenError(err)
		}

		switch token := token.(type) {
		case json.Delim:
			if token == '}' || token == ']' {
				out.WriteByte(byte(token))
				frames = frames[:len(frames)-1]
				tracker.leave()
				closed()
			} else {
				if len(frames) >= maxJSONDepth {
					return nil, nil, 0, errTooDeep
				}

				begin()
				out.WriteByte(byte(token))

				tracker.enter(len(frames)-1, len(frames) > 0 && frames[len(frames)-1].object)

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
				if tracker.member(n-1, token) {
					if err := skipValue(decoder, len(frames)); err != nil {
						return nil, nil, 0, err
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
		return nil, nil, 0, errors.New("not valid JSON: data after the first value")
	}

	names := make([]string, 0, len(removed))
	for name := range removed {
		names = append(names, name)
	}

	slices.Sort(names)

	return out.Bytes(), names, tracker.steps, nil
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
			return tokenError(err)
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
