package plugins

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// exactBase is embedded in exactDocument, so that its fields are read at the top
// level of the object.
type exactBase struct {
	Name string `json:"name"`
}

type exactItem struct {
	Path   string `json:"path"`
	Policy string `json:"policy,omitempty"`
}

// exactSelf decodes itself, so the keys inside it are not looked into.
type exactSelf struct{ Raw string }

func (s *exactSelf) UnmarshalJSON(data []byte) error {
	s.Raw = string(data)

	return nil
}

type exactDocument struct {
	exactBase

	Version int                  `json:"formatVersion"`
	Items   map[string]exactItem `json:"items"`
	List    []exactItem          `json:"list,omitempty"`
	At      time.Time            `json:"at,omitzero"`
	Own     exactSelf            `json:"own,omitzero"`
	Skipped string               `json:"-"`
	Note    *string              `json:"note,omitempty"`
}

func TestUnmarshalExact(t *testing.T) {
	const base = `"name":"a","formatVersion":1,"items":{}`

	tests := []struct {
		name    string
		data    string
		wantErr string
	}{
		{name: "a document with every key", data: `{` + base + `,"list":[{"path":"x"}],"at":"2026-05-01T12:00:00Z","own":{"ANY":1},"note":"n"}`},
		{name: "the optional keys left out", data: `{` + base + `}`},
		{name: "a null member", data: `{"name":"a","formatVersion":1,"items":null}`},
		{name: "an item with its optional key", data: `{` + base + `,"list":[{"path":"x","policy":"p"}]}`},

		{name: "not JSON", data: `{"name":`, wantErr: "not valid JSON"},
		{name: "empty", data: ``, wantErr: "not valid JSON"},
		{name: "a duplicate key", data: `{` + base + `,"name":"b"}`, wantErr: `duplicate key "name"`},
		{name: "the same key in two cases", data: `{` + base + `,"NAME":"b"}`, wantErr: `the key "NAME" is written in another case, it must be "name"`},
		{name: "a key in another case", data: `{"name":"a","FormatVersion":1,"items":{}}`, wantErr: `the key "FormatVersion" is written in another case`},
		{name: "a key of an embedded struct in another case", data: `{"Name":"a","formatVersion":1,"items":{}}`, wantErr: `the key "Name" is written in another case, it must be "name"`},
		{name: "a key of an item in another case", data: `{` + base + `,"list":[{"Path":"x"}]}`, wantErr: `$.list[0]: the key "Path" is written in another case`},
		{name: "a key of an item of a map in another case", data: `{"name":"a","formatVersion":1,"items":{"auth0/a":{"path":"x","POLICY":"p"}}}`, wantErr: `$.items["auth0/a"]: the key "POLICY" is written in another case`},
		{name: "a key that is not known", data: `{` + base + `,"extra":1}`, wantErr: "unknown field"},
		{name: "a key that is not known in an item", data: `{` + base + `,"list":[{"path":"x","extra":1}]}`, wantErr: "unknown field"},
		{name: "a key that the field skips", data: `{` + base + `,"Skipped":"x"}`, wantErr: "unknown field"},
		{name: "a required key that is missing", data: `{"name":"a","items":{}}`, wantErr: `the key "formatVersion" is missing`},
		{name: "a required key of an item that is missing", data: `{` + base + `,"list":[{"policy":"p"}]}`, wantErr: `$.list[0]: the key "path" is missing`},
		{name: "a second document", data: `{` + base + `} {}`, wantErr: "data after the JSON document"},
		{name: "data after the document", data: `{` + base + `} x`, wantErr: "data after the JSON document"},
		{name: "a value of the wrong type", data: `{"name":"a","formatVersion":"1","items":{}}`, wantErr: "cannot unmarshal string"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var got exactDocument

			err := UnmarshalExact([]byte(test.data), &got)

			if test.wantErr == "" {
				require.NoError(t, err)

				return
			}

			require.Error(t, err)
			assert.Contains(t, err.Error(), test.wantErr)
		})
	}

	t.Run("it decodes what it accepts", func(t *testing.T) {
		var got exactDocument

		require.NoError(t, UnmarshalExact([]byte(`{"name":"a","formatVersion":1,"items":{"auth0/a":{"path":"x"}},"own":{"ANY":1}}`), &got))
		assert.Equal(t, "a", got.Name)
		assert.Equal(t, 1, got.Version)
		assert.Equal(t, map[string]exactItem{"auth0/a": {Path: "x"}}, got.Items)
		assert.JSONEq(t, `{"ANY":1}`, got.Own.Raw)
	})

	t.Run("a value that is not a pointer", func(t *testing.T) {
		require.Error(t, UnmarshalExact([]byte(`{}`), exactDocument{}))
	})
}

func TestRejectKeyCaseVariants(t *testing.T) {
	tests := []struct {
		name    string
		data    string
		wantErr string
	}{
		{name: "keys that are exact", data: `{"name":"a","formatVersion":1,"items":{}}`},
		{name: "a key that is not known", data: `{"name":"a","extra":1}`},
		{name: "keys that are missing", data: `{}`},
		{name: "a key in another case", data: `{"NAME":"a"}`, wantErr: `the key "NAME" is written in another case, it must be "name"`},
		{name: "a key in another case in an item", data: `{"items":{"auth0/a":{"Path":"x"}}}`, wantErr: `the key "Path" is written in another case`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := RejectKeyCaseVariants([]byte(test.data), &exactDocument{})

			if test.wantErr == "" {
				require.NoError(t, err)

				return
			}

			require.Error(t, err)
			assert.Contains(t, err.Error(), test.wantErr)
		})
	}
}
