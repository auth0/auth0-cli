package proxy

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/plugins/registry"
	"github.com/auth0/auth0-cli/internal/plugins/registry/registrytest"
)

// loadFixture reads the scope table and the secret fields of testdata.
func loadFixture(t *testing.T) (registry.ScopeTable, registry.SecretFields) {
	t.Helper()

	content, err := os.ReadFile("testdata/scope-table.json")
	require.NoError(t, err)

	var fixture struct {
		ScopeTable   registry.ScopeTable   `json:"scopeTable"`
		SecretFields registry.SecretFields `json:"secretFields"`
	}
	require.NoError(t, json.Unmarshal(content, &fixture))

	return fixture.ScopeTable, fixture.SecretFields
}

// testPolicy returns the policy of the fixture, after the index that holds it
// went through the registry parser.
func testPolicy(t *testing.T) *Policy {
	t.Helper()

	table, fields := loadFixture(t)
	index, err := registry.ParseIndex(registrytest.NewIndexBuilder().SetScopeTable(table).SetSecretFields(fields).Build())
	require.NoError(t, err)

	policy, err := NewPolicy(index)
	require.NoError(t, err)

	return policy
}

// indexWith returns an index with the given rules and the secret field names
// that are removed at any depth.
func indexWith(rules []registry.ScopeRule, names ...string) *registry.Index {
	return indexWithFields(rules, registry.SecretFields{FormatVersion: 2, Anywhere: names})
}

// indexWithFields returns an index with the given rules and secret fields.
func indexWithFields(rules []registry.ScopeRule, fields registry.SecretFields) *registry.Index {
	return &registry.Index{
		ScopeTable:   registry.ScopeTable{FormatVersion: 1, Rules: rules},
		SecretFields: fields,
	}
}

// policyFor returns the policy of an index that removes the given fields.
func policyFor(t *testing.T, fields registry.SecretFields) *Policy {
	t.Helper()

	policy, err := NewPolicy(indexWithFields([]registry.ScopeRule{{Method: "GET", Path: "/api/v2/clients", AnyOf: []string{"read:clients"}}}, fields))
	require.NoError(t, err)

	return policy
}

// memberPath returns the path of a member from its steps, where [*] stands for
// any item of an array.
func memberPath(steps ...string) []pathStep {
	path := make([]pathStep, 0, len(steps))

	for _, step := range steps {
		if step == "[*]" {
			path = append(path, pathStep{item: true})
		} else {
			path = append(path, pathStep{name: step})
		}
	}

	return path
}

func TestNewPolicy(t *testing.T) {
	oneRule := []registry.ScopeRule{{Method: "GET", Path: "/api/v2/clients", AnyOf: []string{"read:clients"}}}

	tests := []struct {
		name    string
		index   *registry.Index
		wantErr error
	}{
		{name: "a valid index", index: indexWith(oneRule, "client_secret")},
		{name: "no index", index: nil, wantErr: ErrNoScopeTable},
		{name: "an index without a scope table", index: &registry.Index{}, wantErr: ErrNoScopeTable},
		{name: "a scope table without rules", index: indexWith(nil, "client_secret"), wantErr: ErrNoScopeTable},
		{name: "a scope table of an unknown format", index: &registry.Index{
			ScopeTable:   registry.ScopeTable{FormatVersion: 2, Rules: oneRule},
			SecretFields: registry.SecretFields{FormatVersion: 2, Anywhere: []string{"client_secret"}},
		}, wantErr: ErrNoScopeTable},
		{name: "secret fields with only paths", index: indexWithFields(oneRule, registry.SecretFields{FormatVersion: 2, Paths: []string{"$.a"}})},
		{name: "secret fields without a format version", index: indexWithFields(oneRule, registry.SecretFields{Anywhere: []string{"client_secret"}}), wantErr: ErrNoSecretFields},
		{name: "no secret fields", index: &registry.Index{ScopeTable: registry.ScopeTable{FormatVersion: 1, Rules: oneRule}}, wantErr: ErrNoSecretFields},
		{name: "secret fields without any field", index: indexWith(oneRule), wantErr: ErrNoSecretFields},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			policy, err := NewPolicy(test.index)

			if test.wantErr != nil {
				require.ErrorIs(t, err, test.wantErr)
				assert.Nil(t, policy)

				return
			}

			require.NoError(t, err)
			assert.NoError(t, policy.usable())
		})
	}
}

func TestNewPolicy_RejectsWhatTheValidatorsReject(t *testing.T) {
	good := []registry.ScopeRule{{Method: "GET", Path: "/api/v2/a", AnyOf: []string{"read:a"}}}
	secret := registry.SecretFields{FormatVersion: 2, Anywhere: []string{"client_secret"}}

	tests := []struct {
		name   string
		rules  []registry.ScopeRule
		fields registry.SecretFields
		want   string
	}{
		{
			name:   "a rule outside the Management API",
			rules:  []registry.ScopeRule{{Method: "GET", Path: "/oauth/token", AnyOf: []string{"read:a"}}},
			fields: secret,
			want:   "scopeTable.rules[0]",
		},
		{
			name:   "a secret field name with a dot",
			rules:  good,
			fields: registry.SecretFields{FormatVersion: 2, Anywhere: []string{"options.client_secret"}},
			want:   "secretFields.anywhere[0]:",
		},
		{
			name:   "an ambiguous name that is removed at any depth",
			rules:  good,
			fields: registry.SecretFields{FormatVersion: 2, Anywhere: []string{"Password"}},
			want:   "secretFields.anywhere[0]:",
		},
		{
			name:   "a path that does not end in a member",
			rules:  good,
			fields: registry.SecretFields{FormatVersion: 2, Paths: []string{"$[*]"}},
			want:   "secretFields.paths[0]:",
		},
		{
			name:   "the first version of the secret fields",
			rules:  good,
			fields: registry.SecretFields{FormatVersion: 1, Anywhere: []string{"client_secret"}},
			want:   "secretFields.formatVersion:",
		},
		{
			name:   "an unknown version of the secret fields",
			rules:  good,
			fields: registry.SecretFields{FormatVersion: 3, Anywhere: []string{"client_secret"}},
			want:   "secretFields.formatVersion:",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			policy, err := NewPolicy(indexWithFields(test.rules, test.fields))

			assert.Nil(t, policy)
			require.ErrorIs(t, err, registry.ErrInvalidIndex)
			assert.Contains(t, err.Error(), test.want)
		})
	}
}

func TestPolicy_match(t *testing.T) {
	rules := []registry.ScopeRule{
		// Written in the order that makes a naive first match wrong.
		{Method: "GET", Path: "/api/v2/clients/{id}", AnyOf: []string{"read:client"}},
		{Method: "GET", Path: "/api/v2/clients/count", AnyOf: []string{"read:count"}},
		{Method: "GET", Path: "/api/v2/a/{x}/c", AnyOf: []string{"read:param_first"}},
		{Method: "GET", Path: "/api/v2/a/b/{y}", AnyOf: []string{"read:literal_first"}},
		{Method: "GET", Path: "/api/v2/a/b/c", AnyOf: []string{"read:exact"}},
		{Method: "DELETE", Path: "/api/v2/clients/{id}", AnyOf: []string{"delete:client"}},
		{Method: "GET", Path: "/api/v2/Users", AnyOf: []string{"read:users"}},
	}

	policy, err := NewPolicy(indexWith(rules, "client_secret"))
	require.NoError(t, err)

	tests := []struct {
		name     string
		method   string
		segments []string
		want     string
	}{
		{name: "a parameter matches one segment", method: "GET", segments: []string{"clients", "abc"}, want: "read:client"},
		{name: "a literal beats a parameter", method: "GET", segments: []string{"clients", "count"}, want: "read:count"},
		{name: "the first difference decides, a literal beats a parameter", method: "GET", segments: []string{"a", "b", "x"}, want: "read:literal_first"},
		{name: "an exact rule beats both", method: "GET", segments: []string{"a", "b", "c"}, want: "read:exact"},
		{name: "a parameter in the middle", method: "GET", segments: []string{"a", "z", "c"}, want: "read:param_first"},
		{name: "the method picks the rule", method: "DELETE", segments: []string{"clients", "abc"}, want: "delete:client"},
		{name: "a method the rule does not list", method: "PATCH", segments: []string{"clients", "abc"}},
		{name: "a method with a literal rule only", method: "DELETE", segments: []string{"clients", "count"}, want: "delete:client"},
		{name: "one segment too many", method: "GET", segments: []string{"clients", "abc", "def"}},
		{name: "one segment too few", method: "GET", segments: []string{"clients"}},
		{name: "a literal is case sensitive", method: "GET", segments: []string{"users"}},
		{name: "a literal matches in its own case", method: "GET", segments: []string{"Users"}, want: "read:users"},
		{name: "a parameter does not match an empty segment", method: "GET", segments: []string{"clients", ""}},
		{name: "an unknown resource", method: "GET", segments: []string{"other"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			matched, ok := policy.match(test.method, test.segments)

			assert.Equal(t, test.want != "", ok)

			if test.want != "" {
				assert.Equal(t, []string{test.want}, matched.anyOf)
			}
		})
	}
}

func TestRule_allowedBy(t *testing.T) {
	r := rule{anyOf: []string{"read:clients", "read:client_keys"}}

	tests := []struct {
		name     string
		declared []string
		want     bool
	}{
		{name: "the first alternative", declared: []string{"read:clients"}, want: true},
		{name: "the other alternative", declared: []string{"read:users", "read:client_keys"}, want: true},
		{name: "none of them", declared: []string{"read:users"}},
		{name: "nothing declared"},
		{name: "a scope in another case", declared: []string{"READ:CLIENTS"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, r.allowedBy(scopeSet(test.declared...)))
		})
	}
}

func TestRule_allowedByAFieldScope(t *testing.T) {
	r := rule{anyOf: []string{"read:connections"}, fieldScopes: []string{"read:connections_options", "read:connections_extra"}}
	other := rule{anyOf: []string{"read:connections"}}

	tests := []struct {
		name     string
		rule     rule
		declared []string
		want     bool
	}{
		{name: "the alternative", rule: r, declared: []string{"read:connections"}, want: true},
		{name: "only a field scope", rule: r, declared: []string{"read:connections_options"}, want: true},
		{name: "only the other field scope", rule: r, declared: []string{"read:connections_extra"}, want: true},
		{name: "both kinds", rule: r, declared: []string{"read:connections", "read:connections_options"}, want: true},
		{name: "a field scope that the rule does not list", rule: other, declared: []string{"read:connections_options"}},
		{name: "a field scope in another case", rule: r, declared: []string{"READ:CONNECTIONS_OPTIONS"}},
		{name: "an unrelated scope", rule: r, declared: []string{"read:clients"}},
		{name: "nothing declared", rule: r},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, test.rule.allowedBy(scopeSet(test.declared...)))
		})
	}
}

func TestNewPolicy_CompilesFieldScopesIntoTheirOwnRule(t *testing.T) {
	policy := testPolicy(t)

	withField, ok := policy.match("GET", []string{"connections", "con_123"})
	require.True(t, ok)
	assert.Equal(t, []string{"read:connections"}, withField.anyOf)
	assert.Equal(t, []string{"read:connections_options"}, withField.fieldScopes)

	without, ok := policy.match("GET", []string{"connections"})
	require.True(t, ok)
	assert.Empty(t, without.fieldScopes)
}

func TestPolicy_ambiguousIgnoresFieldScopes(t *testing.T) {
	// The rules overlap when letter case is ignored, and one of them has a field
	// scope. The call must still be ambiguous, whatever the command declared.
	policy, err := NewPolicy(indexWith([]registry.ScopeRule{
		{Method: "GET", Path: "/api/v2/organizations/{id}/members", AnyOf: []string{"read:organization_members"}, FieldScopes: []string{"read:organization_members_extra"}},
		{Method: "GET", Path: "/api/v2/organizations/name/{name}", AnyOf: []string{"read:organizations"}},
	}, "client_secret"))
	require.NoError(t, err)

	segments := []string{"organizations", "NAME", "members"}
	matched, ok := policy.match("GET", segments)
	require.True(t, ok)

	assert.True(t, policy.ambiguous("GET", segments, matched))
	assert.False(t, policy.ambiguous("GET", []string{"organizations", "org_ABC", "members"}, matched))
}

func TestPolicy_isSecret(t *testing.T) {
	policy := testPolicy(t)

	tests := []struct {
		name string
		path []string
		want bool
	}{
		{name: "a name that is removed at any depth", path: []string{"client_secret"}, want: true},
		{name: "a name removed at any depth, in another case", path: []string{"Client_Secret"}, want: true},
		{name: "a name removed at any depth, in capitals", path: []string{"SIGNING_KEYS"}, want: true},
		{name: "a name removed at any depth, below objects and arrays", path: []string{"a", "[*]", "b", "client_secret"}, want: true},
		{name: "another name", path: []string{"client_id"}, want: false},
		{name: "a longer name", path: []string{"client_secret_expires_at"}, want: false},
		{name: "a member below an item is not the item", path: []string{"client_secret", "[*]"}, want: false},
		{name: "no path", path: nil, want: false},
		{name: "a path", path: []string{"credentials", "password"}, want: true},
		{name: "a path in another case", path: []string{"CREDENTIALS", "Password"}, want: true},
		{name: "a path below an item", path: []string{"[*]", "options", "bindPassword"}, want: true},
		{name: "the name of a path at the root", path: []string{"password"}, want: false},
		{name: "the name of a path one level too deep", path: []string{"a", "credentials", "password"}, want: false},
		{name: "the name of a path one level too shallow", path: []string{"credentials"}, want: false},
		{name: "a path with an array step where the response has an object", path: []string{"[*]", "credentials", "password"}, want: false},
		{name: "a path with an object step where the response has an array", path: []string{"x", "options", "bindPassword"}, want: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, policy.isSecret(memberPath(test.path...)))
		})
	}
}

func TestPolicy_isSecretDoesNotConfuseAMemberCalledLikeAnItem(t *testing.T) {
	policy := policyFor(t, registry.SecretFields{FormatVersion: 2, Paths: []string{"$[*].a"}})

	assert.True(t, policy.isSecret(memberPath("[*]", "a")))
	assert.False(t, policy.isSecret([]pathStep{{name: "[*]"}, {name: "a"}}), "a member whose name is [*] is not an item")
}

func TestPolicy_isSecretFollowsEqualFold(t *testing.T) {
	policy := testPolicy(t)

	tests := []struct {
		name string
		key  string
	}{
		{name: "a long s", key: "client_\u017fecret"},
		{name: "a capital long s", key: "CLIENT_\u017fECRET"},
		{name: "a Kelvin sign", key: "signing_\u212aeys"},
		{name: "a Kelvin sign in the middle of a name", key: "private_\u212aey"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// The test is only about names that EqualFold treats as the same.
			require.True(t, strings.EqualFold(test.key, "client_secret") || strings.EqualFold(test.key, "signing_keys") || strings.EqualFold(test.key, "private_key"))
			assert.True(t, policy.isSecret(memberPath(test.key)))

			got, _, err := stripSecrets([]byte(`{"`+test.key+`":"s","ok":1}`), policy)
			require.NoError(t, err)
			assert.JSONEq(t, `{"ok":1}`, string(got))
		})
	}

	assert.False(t, policy.isSecret(memberPath("client_\u0131secret")), "a dotless i is not a case variant of anything in the list")

	t.Run("in a path", func(t *testing.T) {
		// The long s is a case variant of s.
		assert.True(t, policy.isSecret(memberPath("option\u017f", "bindPassword")))
	})
}

// descendantPolicy returns the policy of the paths of a flow, whose actions hold
// actions in params.then and params.else.
func descendantPolicy(t *testing.T) *Policy {
	t.Helper()

	return policyFor(t, registry.SecretFields{FormatVersion: 2, Paths: []string{"$.actions[*]..params.token", "$.actions[*]..params.basic.password"}})
}

func TestNewPolicy_CompilesDescendantSteps(t *testing.T) {
	policy := policyFor(t, registry.SecretFields{FormatVersion: 2, Paths: []string{"$.actions[*]..params.basic.password", "$.a..client_secret"}})

	assert.Equal(t, []secretPath{
		{{name: "actions"}, {item: true}, {name: "params", descend: true}, {name: "basic"}, {name: "password"}},
		{{name: "a"}, {name: "client_secret", descend: true}},
	}, policy.secretPaths)

	_, err := NewPolicy(indexWithFields([]registry.ScopeRule{{Method: "GET", Path: "/api/v2/clients", AnyOf: []string{"read:clients"}}}, registry.SecretFields{FormatVersion: 2, Paths: []string{"$.actions[*]..token"}}))
	require.ErrorIs(t, err, registry.ErrInvalidIndex)
	assert.ErrorContains(t, err, "right after a descendant step")
}

func TestPolicy_isSecretByDescendantStep(t *testing.T) {
	policy := descendantPolicy(t)

	tests := []struct {
		name string
		path []string
		want bool
	}{
		{name: "the password of an action", path: []string{"actions", "[*]", "params", "basic", "password"}, want: true},
		{name: "the token of an action", path: []string{"actions", "[*]", "params", "token"}, want: true},
		{name: "the password of an action nested once", path: []string{"actions", "[*]", "params", "else", "[*]", "params", "basic", "password"}, want: true},
		{name: "the token of an action nested three times", path: []string{"actions", "[*]", "params", "else", "[*]", "params", "then", "[*]", "params", "else", "[*]", "params", "token"}, want: true},
		{name: "in another case", path: []string{"Actions", "[*]", "PARAMS", "else", "[*]", "Params", "Basic", "PASSWORD"}, want: true},
		{name: "the password of the authentication methods", path: []string{"options", "authentication_methods", "password"}, want: false},
		{name: "the password without the actions", path: []string{"params", "basic", "password"}, want: false},
		{name: "the password of the actions without an item", path: []string{"actions", "params", "basic", "password"}, want: false},
		{name: "the token of an action that is not below params", path: []string{"actions", "[*]", "else", "[*]", "token"}, want: false},
		{name: "a member below the password", path: []string{"actions", "[*]", "params", "basic", "password", "x"}, want: false},
		{name: "the item of the actions", path: []string{"actions", "[*]"}, want: false},
		{name: "no path", path: nil, want: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, policy.isSecret(memberPath(test.path...)))
		})
	}

	t.Run("a member called like an item is not an item", func(t *testing.T) {
		assert.False(t, policy.isSecret([]pathStep{{name: "actions"}, {name: "[*]"}, {name: "params"}, {name: "token"}}))
	})
}

func TestSecretPath_matchesDescendantStepsOnADeepPath(t *testing.T) {
	// A path as deep as the body parser reads, against patterns that make a
	// matcher that tries every way of placing the descendant steps explode. How
	// the work grows with the depth is checked by the stripper test of the same
	// kind.
	const steps = 10000

	path := make([]pathStep, steps)
	for n := range path {
		path[n] = pathStep{name: "a"}
	}

	tests := []struct {
		name    string
		pattern string
		path    []pathStep
		want    bool
	}{
		{name: "two descendant steps that match", pattern: "$.a..a..a.a", path: path, want: true},
		{name: "two descendant steps that do not match", pattern: "$.a..a..a.b", path: append(append([]pathStep{}, path...), pathStep{name: "c"}), want: false},
		{name: "two descendant steps that match the last step only", pattern: "$.a..a..a.b", path: append(append([]pathStep{}, path...), pathStep{name: "b"}), want: true},
		{name: "two descendant steps and an item that never comes", pattern: "$.a..a[*]..a.a", path: path, want: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			compiled, err := compileSecretPath(test.pattern)
			require.NoError(t, err)

			assert.Equal(t, test.want, compiled.matches(test.path))
		})
	}
}

// TestSecretPath_matchesTheContractVectors runs the vectors that the registry
// package runs on registry.MatchSecretPath on the matcher of the proxy, so the
// two cannot differ.
func TestSecretPath_matchesTheContractVectors(t *testing.T) {
	content, err := os.ReadFile("../registry/testdata/secret-fields-contract-vectors.json")
	require.NoError(t, err)

	var vectors struct {
		Match []struct {
			Name    string   `json:"name"`
			Pattern string   `json:"pattern"`
			Path    []string `json:"path"`
			Matches bool     `json:"matches"`
		} `json:"match"`
	}
	require.NoError(t, json.Unmarshal(content, &vectors))
	require.NotEmpty(t, vectors.Match)

	for _, vector := range vectors.Match {
		t.Run(vector.Name, func(t *testing.T) {
			compiled, err := compileSecretPath(vector.Pattern)
			require.NoError(t, err)

			assert.Equal(t, vector.Matches, compiled.matches(memberPath(vector.Path...)))

			// The member is secret for a policy with only this path.
			policy := policyFor(t, registry.SecretFields{FormatVersion: 2, Paths: []string{vector.Pattern}})
			assert.Equal(t, vector.Matches, policy.isSecret(memberPath(vector.Path...)))
		})
	}
}

// keptFields are secret fields for the tests of KeepSecrets: two names that are
// removed at any depth, and two paths.
var keptFields = registry.SecretFields{
	FormatVersion: 2,
	Anywhere:      []string{"client_secret", "encryption_key", "signing_keys"},
	Paths:         []string{"$.options.bindPassword", "$[*].creds.token"},
}

func TestPolicy_KeepSecrets(t *testing.T) {
	tests := []struct {
		name string
		keep []string
		body string
		want string
	}{
		{
			name: "a name removed anywhere, kept at exactly the path",
			keep: []string{"$.token_encryption.encryption_key"},
			body: `{"token_encryption":{"encryption_key":"k1","nested":{"encryption_key":"k2"}},"other":{"encryption_key":"k3"},"encryption_key":"k4"}`,
			want: `{"token_encryption":{"encryption_key":"k1","nested":{}},"other":{}}`,
		},
		{
			name: "a name removed anywhere, kept at the root",
			keep: []string{"$.client_secret"},
			body: `{"client_secret":"a","x":{"client_secret":"b"}}`,
			want: `{"client_secret":"a","x":{}}`,
		},
		{
			name: "a member removed by a path",
			keep: []string{"$.options.bindPassword"},
			body: `{"options":{"bindPassword":"x","scope":"openid"}}`,
			want: `{"options":{"bindPassword":"x","scope":"openid"}}`,
		},
		{
			name: "a member removed by a path, kept in every item",
			keep: []string{"$[*].creds.token"},
			body: `[{"creds":{"token":"a"}},{"creds":{"token":"b"}}]`,
			want: `[{"creds":{"token":"a"}},{"creds":{"token":"b"}}]`,
		},
		{
			name: "an item step in the kept path",
			keep: []string{"$[*].client_secret"},
			body: `[{"client_secret":"a"},{"x":{"client_secret":"b"}}]`,
			want: `[{"client_secret":"a"},{"x":{}}]`,
		},
		{
			name: "a kept path that has the wrong shape keeps nothing",
			keep: []string{"$[*].client_secret"},
			body: `{"client_secret":"a"}`,
			want: `{}`,
		},
		{
			name: "a descendant step in the kept path",
			keep: []string{"$.options..encryption_key"},
			body: `{"options":{"x":{"y":{"encryption_key":"k"}}},"z":{"encryption_key":"q"}}`,
			want: `{"options":{"x":{"y":{"encryption_key":"k"}}},"z":{}}`,
		},
		{
			name: "the names of a kept path are compared without regard to case",
			keep: []string{"$.Token_Encryption.ENCRYPTION_KEY"},
			body: `{"token_encryption":{"encryption_key":"k1"},"TOKEN_ENCRYPTION":{"Encryption_Key":"k2"}}`,
			want: `{"token_encryption":{"encryption_key":"k1"},"TOKEN_ENCRYPTION":{"Encryption_Key":"k2"}}`,
		},
		{
			name: "what a kept member holds is still checked",
			keep: []string{"$.signing_keys"},
			body: `{"signing_keys":{"client_secret":"s","kid":"k"}}`,
			want: `{"signing_keys":{"kid":"k"}}`,
		},
		{
			name: "a member of the same name below a kept member is still removed",
			keep: []string{"$.signing_keys"},
			body: `{"signing_keys":{"signing_keys":{"a":1},"b":2}}`,
			want: `{"signing_keys":{"b":2}}`,
		},
		{
			name: "keeping a member that is not secret does not keep a secret below it",
			keep: []string{"$.options"},
			body: `{"options":{"bindPassword":"x","scope":"openid"}}`,
			want: `{"options":{"scope":"openid"}}`,
		},
		{
			name: "a kept path that is not secret changes nothing",
			keep: []string{"$.client_id"},
			body: `{"client_id":"a","client_secret":"s"}`,
			want: `{"client_id":"a"}`,
		},
		{
			name: "one kept path does not keep another secret",
			keep: []string{"$.token_encryption.encryption_key"},
			body: `{"token_encryption":{"encryption_key":"k","client_secret":"s"}}`,
			want: `{"token_encryption":{"encryption_key":"k"}}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			policy, err := policyFor(t, keptFields).KeepSecrets(test.keep)
			require.NoError(t, err)

			got, _, err := stripSecrets([]byte(test.body), policy)

			require.NoError(t, err)
			assert.JSONEq(t, test.want, string(got))
		})
	}
}

func TestPolicy_KeepSecrets_AddsToWhatThePolicyKeeps(t *testing.T) {
	once, err := policyFor(t, keptFields).KeepSecrets([]string{"$.client_secret"})
	require.NoError(t, err)

	twice, err := once.KeepSecrets([]string{"$.encryption_key"})
	require.NoError(t, err)

	got, _, err := stripSecrets([]byte(`{"client_secret":"a","encryption_key":"b","signing_keys":"c"}`), twice)

	require.NoError(t, err)
	assert.JSONEq(t, `{"client_secret":"a","encryption_key":"b"}`, string(got))
	assert.Len(t, once.keptPaths, 1, "the first copy did not change")
}

func TestPolicy_KeepSecrets_CopiesDoNotShareTheirKeptPaths(t *testing.T) {
	// A parent whose kept paths have room to grow would let two copies made from
	// it write into the same array if KeepSecrets appended to it in place.
	first, err := parseSecretPath("$.client_secret")
	require.NoError(t, err)

	parent := *policyFor(t, keptFields)
	parent.keptPaths = append(make([]secretPath, 0, 4), first)

	left, err := parent.KeepSecrets([]string{"$.encryption_key"})
	require.NoError(t, err)

	right, err := parent.KeepSecrets([]string{"$.signing_keys"})
	require.NoError(t, err)

	const body = `{"client_secret":"a","encryption_key":"b","signing_keys":"c"}`

	got, _, err := stripSecrets([]byte(body), left)
	require.NoError(t, err)
	assert.JSONEq(t, `{"client_secret":"a","encryption_key":"b"}`, string(got))

	got, _, err = stripSecrets([]byte(body), right)
	require.NoError(t, err)
	assert.JSONEq(t, `{"client_secret":"a","signing_keys":"c"}`, string(got))
}

func TestPolicy_KeepSecrets_DoesNotChangeThePolicy(t *testing.T) {
	policy := policyFor(t, keptFields)

	kept, err := policy.KeepSecrets([]string{"$.client_secret"})
	require.NoError(t, err)
	require.NotSame(t, policy, kept)

	assert.Empty(t, policy.keptPaths)

	const body = `{"client_secret":"a","x":1}`

	got, names, err := stripSecrets([]byte(body), policy)
	require.NoError(t, err)
	assert.JSONEq(t, `{"x":1}`, string(got), "the policy that was copied still removes the member")
	assert.Equal(t, []string{"client_secret"}, names)
	assert.True(t, policy.isSecret(memberPath("client_secret")), "the policy that was copied still says it is secret")

	got, names, err = stripSecrets([]byte(body), kept)
	require.NoError(t, err)
	assert.JSONEq(t, body, string(got))
	assert.Empty(t, names)
}

func TestPolicy_KeepSecrets_ReturnsThePolicyForNoPattern(t *testing.T) {
	policy := policyFor(t, keptFields)

	for name, patterns := range map[string][]string{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			kept, err := policy.KeepSecrets(patterns)

			require.NoError(t, err)
			assert.Same(t, policy, kept)
		})
	}
}

func TestPolicy_KeepSecrets_RejectsWhatItCannotKeep(t *testing.T) {
	many := func(count int) []string {
		patterns := make([]string, 0, count)
		for n := range count {
			patterns = append(patterns, fmt.Sprintf("$.a%d.client_secret", n))
		}

		return patterns
	}

	tests := []struct {
		name     string
		patterns []string
	}{
		{name: "a bare name", patterns: []string{"client_secret"}},
		{name: "a path that ends in an item", patterns: []string{"$.a[*]"}},
		{name: "a path with too many descendant steps", patterns: []string{"$.a..b..c..d"}},
		{name: "an empty pattern", patterns: []string{""}},
		{name: "the second pattern is the bad one", patterns: []string{"$.client_secret", "nope"}},
		{name: "more than the manifest allows", patterns: many(maxKeptSecrets + 1)},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			kept, err := policyFor(t, keptFields).KeepSecrets(test.patterns)

			require.ErrorIs(t, err, ErrInvalidKeptSecret)
			assert.NotErrorIs(t, err, registry.ErrInvalidIndex)
			assert.Nil(t, kept)

			for _, pattern := range test.patterns {
				if len(pattern) > 3 {
					assert.NotContains(t, err.Error(), pattern, "the error names a position and not a pattern")
				}
			}
		})
	}

	t.Run("the position of the bad pattern", func(t *testing.T) {
		_, err := policyFor(t, keptFields).KeepSecrets([]string{"$.client_secret", "nope"})

		assert.Contains(t, err.Error(), "entry 1")
	})

	t.Run("exactly the limit", func(t *testing.T) {
		kept, err := policyFor(t, keptFields).KeepSecrets(many(maxKeptSecrets))

		require.NoError(t, err)
		assert.Len(t, kept.keptPaths, maxKeptSecrets)
	})

	t.Run("the limit counts what the policy already keeps", func(t *testing.T) {
		kept, err := policyFor(t, keptFields).KeepSecrets(many(maxKeptSecrets))
		require.NoError(t, err)

		_, err = kept.KeepSecrets([]string{"$.client_secret"})

		require.ErrorIs(t, err, ErrInvalidKeptSecret)
	})

	t.Run("a nil policy", func(t *testing.T) {
		var policy *Policy

		_, err := policy.KeepSecrets([]string{"$.client_secret"})

		require.ErrorIs(t, err, ErrNoScopeTable)
	})
}

func TestPolicy_isSecretHonorsTheKeptPaths(t *testing.T) {
	policy, err := policyFor(t, keptFields).KeepSecrets([]string{"$.token_encryption.encryption_key", "$.options.bindPassword"})
	require.NoError(t, err)

	tests := []struct {
		name string
		path []string
		want bool
	}{
		{name: "a name kept at its path", path: []string{"token_encryption", "encryption_key"}, want: false},
		{name: "a name kept at its path, in another case", path: []string{"Token_Encryption", "ENCRYPTION_KEY"}, want: false},
		{name: "the name at another path", path: []string{"other", "encryption_key"}, want: true},
		{name: "the name one level below the path", path: []string{"token_encryption", "nested", "encryption_key"}, want: true},
		{name: "the name at the root", path: []string{"encryption_key"}, want: true},
		{name: "a member of a path that is kept", path: []string{"options", "bindPassword"}, want: false},
		{name: "another secret next to a kept one", path: []string{"token_encryption", "client_secret"}, want: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, policy.isSecret(memberPath(test.path...)))
		})
	}
}

// The matching below is the reference that the tests check the stripper
// against, so only the tests call it.

// matches reports whether the path leads to the member that the pattern points
// at: every step has to match, and there can be no more and no fewer steps. A
// descendant step matches one or more steps of the path, the last of which is the
// member it names, so the same path can match a pattern in more than one way.
//
// It follows the pattern with the set of the places in it that the steps so far
// can have reached, so the work is bound by the length of the path times the
// length of the pattern, and a body nested deeply cannot make it explode. It is
// the same as registry.MatchSecretPath, which the contract vectors check, and
// the stripper does the same one step at a time with advance.
func (s secretPath) matches(path []pathStep) bool {
	// The pattern ends in a name, so the member must be called that. This keeps
	// most of the members from reaching the loop below.
	if len(path) == 0 || !s[len(s)-1].matches(path[len(path)-1]) {
		return false
	}

	reached := startOfPath

	for _, actual := range path {
		if reached = s.advance(reached, actual); reached == 0 {
			return false
		}
	}

	return s.complete(reached)
}

// isSecret reports whether the member at the path is one that responses must not
// carry. The last step of the path is the member. It is one of the fields that
// are removed at any depth, or it is at one of the paths, and it is not at one of
// the kept paths.
func (p *Policy) isSecret(path []pathStep) bool {
	if len(path) == 0 || path[len(path)-1].item {
		return false
	}

	_, secret := p.anywhere[foldName(path[len(path)-1].name)]
	secret = secret || slices.ContainsFunc(p.secretPaths, func(s secretPath) bool { return s.matches(path) })

	return secret && !slices.ContainsFunc(p.keptPaths, func(s secretPath) bool { return s.matches(path) })
}
