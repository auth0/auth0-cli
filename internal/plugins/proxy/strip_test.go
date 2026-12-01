package proxy

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/plugins/registry"
)

func TestStripSecrets(t *testing.T) {
	policy := testPolicy(t)

	tests := []struct {
		name string
		body string
		want string
	}{
		{name: "a top level secret", body: `{"client_id":"a","client_secret":"s"}`, want: `{"client_id":"a"}`},
		{name: "the first member", body: `{"client_secret":"s","client_id":"a"}`, want: `{"client_id":"a"}`},
		{name: "the only member", body: `{"client_secret":"s"}`, want: `{}`},
		{name: "removed and not nulled", body: `{"a":1,"private_key":null}`, want: `{"a":1}`},
		{name: "a nested object", body: `{"a":{"b":{"client_secret":"s","c":1}}}`, want: `{"a":{"b":{"c":1}}}`},
		{name: "options.client_secret", body: `{"options":{"client_secret":"s","scope":"openid"}}`, want: `{"options":{"scope":"openid"}}`},
		{name: "an array of objects", body: `[{"client_secret":"a","id":1},{"id":2,"signing_keys":[{"cert":"c"}]}]`, want: `[{"id":1},{"id":2}]`},
		{name: "mixed case", body: `{"Client_Secret":"a","SIGNING_KEYS":[],"Encryption_Key":{}}`, want: `{}`},
		{name: "a name written with an escape", body: `{"client\u005fsecret":"a","ok":true}`, want: `{"ok":true}`},
		{name: "a secret with an object value", body: `{"a":1,"signing_keys":{"x":[1,{"y":[]}]},"b":2}`, want: `{"a":1,"b":2}`},
		{name: "a secret with an array value", body: `{"signing_keys":[[1],[{"a":"b"}]],"b":2}`, want: `{"b":2}`},
		{name: "the same secret twice", body: `{"client_secret":"a","x":1,"client_secret":"b"}`, want: `{"x":1}`},
		{name: "a secret as a string value is not a name", body: `{"a":"client_secret"}`, want: `{"a":"client_secret"}`},
		{name: "a secret as an item of an array is not a name", body: `["client_secret",{"client_secret":1}]`, want: `["client_secret",{}]`},
		{name: "a name that only contains a secret name", body: `{"client_secret_expires_at":0,"x_client_secret":1}`, want: `{"client_secret_expires_at":0,"x_client_secret":1}`},
		{name: "scalars and nulls", body: `{"a":true,"b":false,"c":null,"d":"x","e":[]}`, want: `{"a":true,"b":false,"c":null,"d":"x","e":[]}`},
		{name: "numbers as they were", body: `{"a":12345678901234567890,"b":1.10,"c":1e400,"d":-0.0}`, want: `{"a":12345678901234567890,"b":1.10,"c":1e400,"d":-0.0}`},
		{name: "whitespace", body: " {\n\t\"a\" : [ 1 , 2 ] ,\n \"client_secret\" : \"s\" }\n", want: `{"a":[1,2]}`},
		{name: "text with escapes", body: `{"a":"line\nbreak \"quoted\" é <b>"}`, want: "{\"a\":\"line\\nbreak \\\"quoted\\\" é \\u003cb\\u003e\"}"},
		{name: "a top level string", body: `"client_secret"`, want: `"client_secret"`},
		{name: "a top level number", body: `42`, want: `42`},
		{name: "a top level array", body: `[]`, want: `[]`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, _, err := stripSecrets([]byte(test.body), policy)

			require.NoError(t, err)
			assert.Equal(t, test.want, string(got))
		})
	}
}

func TestStripSecrets_ByPath(t *testing.T) {
	const incident = `{"options":{"authentication_methods":{"password":{"enabled":true}},"bindPassword":"x"},"client_secret":"y"}`

	object := registry.SecretFields{FormatVersion: 2, Anywhere: []string{"client_secret"}, Paths: []string{"$.options.bindPassword"}}
	array := registry.SecretFields{FormatVersion: 2, Anywhere: []string{"client_secret"}, Paths: []string{"$[*].options.bindPassword"}}

	tests := []struct {
		name   string
		fields registry.SecretFields
		body   string
		want   string
	}{
		{
			name:   "the member called password under authentication_methods stays",
			fields: object,
			body:   incident,
			want:   `{"options":{"authentication_methods":{"password":{"enabled":true}}}}`,
		},
		{
			name:   "the same in every item of an array",
			fields: array,
			body:   "[" + incident + "," + incident + "]",
			want:   `[{"options":{"authentication_methods":{"password":{"enabled":true}}}},{"options":{"authentication_methods":{"password":{"enabled":true}}}}]`,
		},
		{
			name:   "a path that ends in password leaves the password of authentication_methods",
			fields: registry.SecretFields{FormatVersion: 2, Anywhere: []string{"client_secret"}, Paths: []string{"$.credentials.password"}},
			body:   `{"options":{"authentication_methods":{"password":{"enabled":true}}},"credentials":{"password":"p","user":"u"},"password":true}`,
			want:   `{"options":{"authentication_methods":{"password":{"enabled":true}}},"credentials":{"user":"u"},"password":true}`,
		},
		{
			name:   "a path does not match the same name one level deeper",
			fields: object,
			body:   `{"x":{"options":{"bindPassword":"a"}},"options":{"y":{"bindPassword":"b"}}}`,
			want:   `{"x":{"options":{"bindPassword":"a"}},"options":{"y":{"bindPassword":"b"}}}`,
		},
		{
			name:   "a path does not match the same name one level up",
			fields: object,
			body:   `{"bindPassword":"a","options":{"bindPassword":"b"}}`,
			want:   `{"bindPassword":"a","options":{}}`,
		},
		{
			name:   "a path with no item does not match inside an array",
			fields: object,
			body:   `[{"options":{"bindPassword":"a"}}]`,
			want:   `[{"options":{"bindPassword":"a"}}]`,
		},
		{
			name:   "a path with an item does not match an object",
			fields: array,
			body:   `{"options":{"bindPassword":"a"}}`,
			want:   `{"options":{"bindPassword":"a"}}`,
		},
		{
			name:   "an item matches an array and not an object with the same shape",
			fields: registry.SecretFields{FormatVersion: 2, Paths: []string{"$.list[*].token"}},
			body:   `{"list":[{"token":"a"},{"id":1,"token":"b"}],"other":{"x":{"token":"c"}}}`,
			want:   `{"list":[{},{"id":1}],"other":{"x":{"token":"c"}}}`,
		},
		{
			name:   "an item in an array of arrays",
			fields: registry.SecretFields{FormatVersion: 2, Paths: []string{"$[*][*].token"}},
			body:   `[[{"token":"a","id":1}],[{"token":"b"},{"id":2}],{"token":"c"}]`,
			want:   `[[{"id":1}],[{},{"id":2}],{"token":"c"}]`,
		},
		{
			name:   "an item that is not at the level of the path",
			fields: registry.SecretFields{FormatVersion: 2, Paths: []string{"$[*][*].token"}},
			body:   `[{"token":"a"},[[{"token":"b"}]]]`,
			want:   `[{"token":"a"},[[{"token":"b"}]]]`,
		},
		{
			name:   "arrays inside a path",
			fields: registry.SecretFields{FormatVersion: 2, Paths: []string{"$.a[*].b[*].c"}},
			body:   `{"a":[{"b":[{"c":1,"d":2},{"c":3}]},{"b":[]}],"b":[{"c":4}]}`,
			want:   `{"a":[{"b":[{"d":2},{}]},{"b":[]}],"b":[{"c":4}]}`,
		},
		{
			name:   "the path is right after a skipped member and a closed array",
			fields: registry.SecretFields{FormatVersion: 2, Anywhere: []string{"client_secret"}, Paths: []string{"$.a.b.c"}},
			body:   `{"a":{"x":[[{"client_secret":[1,{"k":[]}]}],{"c":1}],"b":{"c":2,"d":3}},"c":4}`,
			want:   `{"a":{"x":[[{}],{"c":1}],"b":{"d":3}},"c":4}`,
		},
		{
			name:   "a removed member is removed with its whole value",
			fields: object,
			body:   `{"options":{"bindPassword":{"a":[1,{"b":2}]},"keep":true}}`,
			want:   `{"options":{"keep":true}}`,
		},
		{
			name:   "case is ignored in a path",
			fields: registry.SecretFields{FormatVersion: 2, Paths: []string{"$.Options[*].BindPassword"}},
			body:   `{"OPTIONS":[{"bindpassword":"a","BINDPASSWORD":"b","ok":1}]}`,
			want:   `{"OPTIONS":[{"ok":1}]}`,
		},
		{
			name:   "case is ignored in a name that is removed at any depth",
			fields: registry.SecretFields{FormatVersion: 2, Anywhere: []string{"Client_Secret"}},
			body:   `{"a":[{"CLIENT_SECRET":1,"b":{"client_secret":2}}]}`,
			want:   `{"a":[{"b":{}}]}`,
		},
		{
			name:   "a name written with an escape in a path",
			fields: object,
			body:   `{"options":{"bind\u0050assword":"a","ok":1}}`,
			want:   `{"options":{"ok":1}}`,
		},
		{
			name:   "a member called like an item is not an item",
			fields: array,
			body:   `{"[*]":{"options":{"bindPassword":"a"}}}`,
			want:   `{"[*]":{"options":{"bindPassword":"a"}}}`,
		},
		{
			name:   "the same path twice",
			fields: object,
			body:   `{"options":{"bindPassword":"a","x":1,"bindPassword":"b"}}`,
			want:   `{"options":{"x":1}}`,
		},
		{
			name:   "a string with the name of a path is not a member",
			fields: object,
			body:   `"bindPassword"`,
			want:   `"bindPassword"`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			policy := policyFor(t, test.fields)

			got, _, err := stripSecrets([]byte(test.body), policy)

			require.NoError(t, err)
			assert.Equal(t, test.want, string(got))
		})
	}
}

func TestStripSecrets_RejectsWhatItCannotRead(t *testing.T) {
	policy := testPolicy(t)

	tests := []struct {
		name string
		body string
	}{
		{name: "text", body: `not json`},
		{name: "a truncated object", body: `{"a":1`},
		{name: "a truncated secret value", body: `{"client_secret":{"a":[1,`},
		{name: "a missing colon", body: `{"a" 1}`},
		{name: "a trailing comma", body: `{"a":1,}`},
		{name: "a second value", body: `{"a":1}{"client_secret":"s"}`},
		{name: "a second value after whitespace", body: "{\"a\":1}\n[\"client_secret\"]"},
		{name: "data after a value", body: `{"a":1} x`},
		{name: "a closing bracket after a value", body: `{"a":1}}`},
		{name: "only whitespace", body: " \n"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, _, err := stripSecrets([]byte(test.body), policy)

			require.Error(t, err)
			assert.Nil(t, got)
		})
	}
}

func TestStripSecrets_DoesNotRecurse(t *testing.T) {
	policy := testPolicy(t)

	// A body can be as deep as encoding/json allows, and it is not read deeper.
	const depth = maxJSONDepth

	deep := func(levels int) string { return strings.Repeat("[", levels) + strings.Repeat("]", levels) }
	nested := func(levels int) string {
		return strings.Repeat(`{"a":`, levels-1) + `{"client_secret":"s"}` + strings.Repeat("}", levels-1)
	}
	skipped := func(levels int) string { return `{"client_secret":` + deep(levels-1) + `,"a":1}` }

	t.Run("the deepest body that is allowed", func(t *testing.T) {
		got, _, err := stripSecrets([]byte(deep(depth)), policy)
		require.NoError(t, err)
		assert.Equal(t, deep(depth), string(got))

		got, _, err = stripSecrets([]byte(nested(depth)), policy)
		require.NoError(t, err)
		assert.Equal(t, strings.Repeat(`{"a":`, depth-1)+`{}`+strings.Repeat("}", depth-1), string(got))

		got, _, err = stripSecrets([]byte(skipped(depth)), policy)
		require.NoError(t, err)
		assert.Equal(t, `{"a":1}`, string(got))
	})

	t.Run("a body that is deeper", func(t *testing.T) {
		for _, levels := range []int{depth + 1, 100000} {
			for name, body := range map[string]string{"arrays": deep(levels), "objects": nested(levels), "a skipped secret": skipped(levels)} {
				got, _, err := stripSecrets([]byte(body), policy)

				require.ErrorIs(t, err, errTooDeep, "%d levels of %s", levels, name)
				assert.Nil(t, got)
			}
		}
	})
}

func TestStripSecrets_NamesWhatItRemoved(t *testing.T) {
	policy := testPolicy(t)

	tests := []struct {
		name string
		body string
		want []string
	}{
		{name: "nothing removed", body: `{"client_id":"a","ok":[1,{"b":2}]}`, want: []string{}},
		{name: "one name", body: `{"client_secret":"s"}`, want: []string{"client_secret"}},
		{name: "sorted", body: `{"signing_keys":[],"client_secret":"s","a":1}`, want: []string{"client_secret", "signing_keys"}},
		{name: "a repeated member counts once", body: `{"client_secret":"a","x":{"client_secret":"b"},"y":[{"client_secret":"c"}]}`, want: []string{"client_secret"}},
		{name: "nested members are named without their path", body: `{"a":{"b":{"signing_keys":[{"client_secret":"s"}]}},"options":{"client_secret":"s"}}`, want: []string{"client_secret", "signing_keys"}},
		{name: "the name as it is written in the body", body: `{"Client_Secret":"a","SIGNING_KEYS":1,"client\u005fsecret":"b"}`, want: []string{"Client_Secret", "SIGNING_KEYS", "client_secret"}},
		{name: "the value is not the name", body: `{"a":"client_secret","client_secret":"s3cr3t"}`, want: []string{"client_secret"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, got, err := stripSecrets([]byte(test.body), policy)

			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}

	t.Run("no names for a body that cannot be read", func(t *testing.T) {
		got, names, err := stripSecrets([]byte(`{"client_secret":"s"`), policy)

		require.Error(t, err)
		assert.Nil(t, got)
		assert.Nil(t, names)
	})
}

func TestStripSecrets_DoesNotNameWhatItKept(t *testing.T) {
	policy, err := policyFor(t, keptFields).KeepSecrets([]string{"$.token_encryption.encryption_key", "$.options.bindPassword"})
	require.NoError(t, err)

	tests := []struct {
		name string
		body string
		want []string
	}{
		{name: "a kept name is not listed", body: `{"token_encryption":{"encryption_key":"k"}}`, want: []string{}},
		{name: "a kept path is not listed", body: `{"options":{"bindPassword":"x"}}`, want: []string{}},
		{name: "the others are still listed", body: `{"client_secret":"s","token_encryption":{"encryption_key":"k"},"options":{"bindPassword":"x"}}`, want: []string{"client_secret"}},
		{name: "the same name removed at another place is listed", body: `{"token_encryption":{"encryption_key":"k"},"other":{"encryption_key":"q"}}`, want: []string{"encryption_key"}},
		{name: "what a kept member holds is listed", body: `{"token_encryption":{"encryption_key":{"client_secret":"s"}}}`, want: []string{"client_secret"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, got, err := stripSecrets([]byte(test.body), policy)

			require.NoError(t, err)
			assert.Equal(t, test.want, got)
			assert.NotContains(t, strippedValue(got), "bindPassword")
		})
	}
}

func TestStrippedValue(t *testing.T) {
	numbered := func(n int) []string {
		names := make([]string, 0, n)
		for i := range n {
			names = append(names, fmt.Sprintf("field_%02d", i))
		}

		return names
	}

	tests := []struct {
		name  string
		names []string
		want  string
	}{
		{name: "none", names: nil, want: ""},
		{name: "one", names: []string{"client_secret"}, want: "client_secret"},
		{name: "sorted and joined without spaces", names: []string{"signing_keys", "client_secret"}, want: "client_secret,signing_keys"},
		{name: "byte order, so capitals come first", names: []string{"b", "B", "a"}, want: "B,a,b"},
		{name: "duplicates", names: []string{"a", "a", "b"}, want: "a,b"},
		{name: "odd bytes are replaced", names: []string{"a b", "c,d", "e\r\nf", "g:h", "\"i\"", "j.k-l_m"}, want: "_i_,a_b,c_d,e__f,g_h,j.k-l_m"},
		{name: "a letter that is more than one byte", names: []string{"client_\u017fecret"}, want: "client___ecret"},
		{name: "names that become equal are listed once", names: []string{"a b", "a_b", "a\tb"}, want: "a_b"},
		{name: "an empty name", names: []string{"", "a"}, want: "_,a"},
		{name: "a long name is cut to 64 bytes", names: []string{strings.Repeat("x", 100)}, want: strings.Repeat("x", 64)},
		{name: "a name of 64 bytes is kept", names: []string{strings.Repeat("y", 64)}, want: strings.Repeat("y", 64)},
		{name: "names cut to the same text are listed once", names: []string{strings.Repeat("z", 64) + "1", strings.Repeat("z", 64) + "2"}, want: strings.Repeat("z", 64)},
		{name: "20 names are all listed", names: numbered(20), want: strings.Join(numbered(20), ",")},
		{name: "more than 20 names are cut to the first 20, with no marker", names: numbered(25), want: strings.Join(numbered(20), ",")},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := strippedValue(test.names)

			assert.Equal(t, test.want, got)

			for _, c := range []byte(got) {
				assert.True(t, c >= ' ' && c < 0x7f, "byte %q is not printable ASCII", c)
			}
		})
	}
}

// flowBody is a response of the flows endpoint: actions that hold actions in
// params.else and params.then, each with a token and a password, to three levels,
// a flag that is named like a secret beside the authentication methods, and
// the same shape below another member that no path covers.
const flowBody = `{
  "id": "flow_1",
  "options": {"authentication_methods": {"password": false, "token": true}},
  "actions": [
    {"id": "a1", "type": "HTTP", "params": {"token": "t1", "basic": {"username": "u1", "password": "p1"}, "else": [
      {"id": "a2", "params": {"token": "t2", "basic": {"username": "u2", "password": "p2"}, "then": [
        {"id": "a3", "params": {"token": "t3", "basic": {"username": "u3", "password": "p3"}, "else": [
          {"id": "a4", "params": {"token": "t4", "basic": {"username": "u4", "password": "p4"}}}
        ]}}
      ]}}
    ]}},
    {"id": "b1", "params": {"basic": {"username": "ub", "password": "pb"}, "then": [{"id": "b2", "params": {"token": "tb"}}]}}
  ],
  "other": [
    {"id": "o1", "params": {"token": "to1", "basic": {"password": "po1"}, "else": [{"id": "o2", "params": {"token": "to2", "basic": {"password": "po2"}}}]}}
  ]
}`

func TestStripSecrets_DescendantSteps(t *testing.T) {
	policy := descendantPolicy(t)

	got, names, err := stripSecrets([]byte(flowBody), policy)

	require.NoError(t, err)
	assert.JSONEq(t, `{
  "id": "flow_1",
  "options": {"authentication_methods": {"password": false, "token": true}},
  "actions": [
    {"id": "a1", "type": "HTTP", "params": {"basic": {"username": "u1"}, "else": [
      {"id": "a2", "params": {"basic": {"username": "u2"}, "then": [
        {"id": "a3", "params": {"basic": {"username": "u3"}, "else": [
          {"id": "a4", "params": {"basic": {"username": "u4"}}}
        ]}}
      ]}}
    ]}},
    {"id": "b1", "params": {"basic": {"username": "ub"}, "then": [{"id": "b2", "params": {}}]}}
  ],
  "other": [
    {"id": "o1", "params": {"token": "to1", "basic": {"password": "po1"}, "else": [{"id": "o2", "params": {"token": "to2", "basic": {"password": "po2"}}}]}}
  ]
}`, string(got))
	assert.Equal(t, []string{"password", "token"}, names)

	for _, secret := range []string{"t1", "t2", "t3", "t4", "tb", "p1", "p2", "p3", "p4", "pb"} {
		assert.NotContains(t, string(got), `"`+secret+`"`)
	}
}

// stripPatternPolicy returns the policy of the patterns that make a matcher do
// the most work on a body nested deeply.
func stripPatternPolicy(t *testing.T, extra int) *Policy {
	t.Helper()

	paths := []string{"$.a..client_secret"}
	for n := range extra {
		paths = append(paths, fmt.Sprintf("$.a..b%d.client_secret", n))
	}

	return policyFor(t, registry.SecretFields{FormatVersion: 2, Paths: paths})
}

func TestStripSecrets_WorkDoesNotGrowWithTheDepth(t *testing.T) {
	// A body as deep as the parser reads, with many members at the bottom that are
	// called like the last name of the patterns. A stripper that matches every
	// member from the root of the body again does work in proportion to the depth
	// for each of them.
	const (
		levels   = 9990
		secrets  = 20000
		patterns = 21
	)

	body := strings.Repeat(`{"a":`, levels) + "{" + strings.TrimSuffix(strings.Repeat(`"client_secret":1,`, secrets), ",") + "}" + strings.Repeat("}", levels)
	want := strings.Repeat(`{"a":`, levels) + "{}" + strings.Repeat("}", levels)
	members := levels + secrets

	for _, kept := range []int{0, maxKeptSecrets} {
		t.Run(fmt.Sprintf("with %d kept paths", kept), func(t *testing.T) {
			policy := stripPatternPolicy(t, patterns-1)
			require.Len(t, policy.secretPaths, patterns)

			// The kept paths have the shape of the secret paths and never point at
			// a member of the body, so every member is still removed.
			var keep []string
			for n := range kept {
				keep = append(keep, fmt.Sprintf("$.a..k%d.client_secret", n))
			}

			policy, err := policy.KeepSecrets(keep)
			require.NoError(t, err)
			require.Len(t, policy.keptPaths, kept)

			started := time.Now()
			got, names, steps, err := stripSecretsCounting([]byte(body), policy)
			elapsed := time.Since(started)

			require.NoError(t, err)
			assert.Equal(t, want, string(got))
			assert.Equal(t, []string{"client_secret"}, names)

			// Every member advances every pattern once at most, whatever its depth.
			assert.LessOrEqual(t, steps, members*(patterns+kept))
			assert.Positive(t, steps)

			// The bound is far above what the work needs, and far below what it takes
			// in proportion to the depth.
			assert.Less(t, elapsed, 5*time.Second)
		})
	}
}

// TestStripSecrets_AgreesWithTheMatchOfAPath checks the stripper, which follows
// the patterns one step at a time, against Policy.isSecret, which matches the
// whole path of every member, on bodies that are made up.
func TestStripSecrets_AgreesWithTheMatchOfAPath(t *testing.T) {
	policy := policyFor(t, registry.SecretFields{
		FormatVersion: 2,
		Anywhere:      []string{"client_secret"},
		Paths:         []string{"$.a..token2", "$.a[*]..b.c", "$[*].a.b2", "$.a..b..c.d", "$.a.b..c", "$.a..a.b"},
	})

	t.Run("without kept paths", func(t *testing.T) {
		agreesWithTheMatchOfAPath(t, policy)
	})

	t.Run("with kept paths", func(t *testing.T) {
		kept, err := policy.KeepSecrets([]string{"$.a.client_secret", "$.a..token2", "$[*].a.b2", "$.a[*]..b.c", "$.a.b.c.client_secret", "$.B..client_secret"})
		require.NoError(t, err)

		agreesWithTheMatchOfAPath(t, kept)
	})
}

// agreesWithTheMatchOfAPath checks that stripSecrets removes the members that the
// policy says are secret, on bodies that are made up.
func agreesWithTheMatchOfAPath(t *testing.T, policy *Policy) {
	t.Helper()

	names := []string{"a", "b", "c", "d", "A", "B", "token2", "b2", "client_secret"}
	random := rand.New(rand.NewPCG(1, 2))

	type node struct {
		keys     []string
		children []*node
		items    []*node
		object   bool
	}

	var build func(depth int) *node

	build = func(depth int) *node {
		n := &node{object: random.IntN(3) > 0}
		if depth == 0 {
			return n
		}

		for range random.IntN(4) {
			child := (*node)(nil)
			if random.IntN(3) > 0 {
				child = build(depth - 1)
			}

			if n.object {
				name := names[random.IntN(len(names))]
				if slices.Contains(n.keys, name) {
					continue
				}

				n.keys = append(n.keys, name)
				n.children = append(n.children, child)
			} else {
				n.items = append(n.items, child)
			}
		}

		return n
	}

	// The reference writes a body the way stripSecrets does, deciding on the whole
	// path of every member.
	var render func(n *node, path []pathStep, out *strings.Builder)

	render = func(n *node, path []pathStep, out *strings.Builder) {
		if n == nil {
			out.WriteString("1")

			return
		}

		if !n.object {
			out.WriteString("[")

			for i, item := range n.items {
				if i > 0 {
					out.WriteString(",")
				}

				render(item, append(slices.Clone(path), pathStep{item: true}), out)
			}

			out.WriteString("]")

			return
		}

		out.WriteString("{")

		written := 0

		for i, key := range n.keys {
			next := append(slices.Clone(path), pathStep{name: key})
			if policy.isSecret(next) {
				continue
			}

			if written > 0 {
				out.WriteString(",")
			}

			written++

			out.WriteString(`"` + key + `":`)
			render(n.children[i], next, out)
		}

		out.WriteString("}")
	}

	var removedSome int

	for range 3000 {
		root := build(6)

		var full, want strings.Builder

		render(root, nil, &want)

		// The same body, written without removing anything.
		var write func(n *node)

		write = func(n *node) {
			switch {
			case n == nil:
				full.WriteString("1")
			case !n.object:
				full.WriteString("[")

				for i, item := range n.items {
					if i > 0 {
						full.WriteString(",")
					}

					write(item)
				}

				full.WriteString("]")
			default:
				full.WriteString("{")

				for i, key := range n.keys {
					if i > 0 {
						full.WriteString(",")
					}

					full.WriteString(`"` + key + `":`)
					write(n.children[i])
				}

				full.WriteString("}")
			}
		}

		write(root)

		got, _, err := stripSecrets([]byte(full.String()), policy)
		require.NoError(t, err)
		require.Equal(t, want.String(), string(got), "body %s", full.String())

		if string(got) != full.String() {
			removedSome++
		}
	}

	assert.Greater(t, removedSome, 100, "the made up bodies must remove something often enough to check anything")
}
