package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/plugins"
)

// syntheticToken returns a token with the given claims that was made for a test:
// its header and payload are base64url encoded JSON, and its signature is not one.
func syntheticToken(t *testing.T, claims map[string]any) string {
	t.Helper()

	encode := func(value any) string {
		data, err := json.Marshal(value)
		require.NoError(t, err)

		return base64.RawURLEncoding.EncodeToString(data)
	}

	return encode(map[string]string{"alg": "RS256", "typ": "JWT"}) + "." + encode(claims) + "." + base64.RawURLEncoding.EncodeToString([]byte("not-a-signature"))
}

// rawToken returns a token whose payload is the given bytes.
func rawToken(payload string) string {
	return "e30." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".c2ln"
}

func TestTokenScopes(t *testing.T) {
	tests := []struct {
		name      string
		token     string
		want      []string
		wantKnown bool
	}{
		{"sorted", syntheticToken(t, map[string]any{"scope": "read:logs read:clients"}), []string{"read:clients", "read:logs"}, true},
		{"duplicates and extra spaces", syntheticToken(t, map[string]any{"scope": "  read:logs   read:clients\tread:logs  "}), []string{"read:clients", "read:logs"}, true},
		{"a name with bad characters is dropped", syntheticToken(t, map[string]any{"scope": "read:clients openid Read:Users read:us-ers read:clients:more https://x/y delete:users"}), []string{"delete:users", "read:clients"}, true},
		{"a name with an underscore before the colon is kept", syntheticToken(t, map[string]any{"scope": "bulk_import:users read:clients"}), []string{"bulk_import:users", "read:clients"}, true},
		{"only bad names", syntheticToken(t, map[string]any{"scope": "openid profile"}), nil, false},
		{"an empty scope", syntheticToken(t, map[string]any{"scope": ""}), nil, false},
		{"an opaque token", "opaquetokenwithoutdots", nil, false},
		{"an empty token", "", nil, false},
		{"two parts", "e30." + base64.RawURLEncoding.EncodeToString([]byte(`{"scope":"read:clients"}`)), nil, false},
		{"four parts", rawToken(`{"scope":"read:clients"}`) + ".extra", nil, false},
		{"a payload that is not base64url", "e30.!!!not-base64!!!.c2ln", nil, false},
		{"a payload with standard base64 characters", "e30." + strings.NewReplacer("-", "+", "_", "/").Replace(base64.RawStdEncoding.EncodeToString([]byte(`{"scope":"read:clients","x":"???>>>"}`))) + ".c2ln", nil, false},
		{"a payload that is not JSON", rawToken("not json"), nil, false},
		{"a payload that is a JSON array", rawToken(`["read:clients"]`), nil, false},
		{"no scope claim", syntheticToken(t, map[string]any{"sub": "user"}), nil, false},
		{"a scope that is a number", syntheticToken(t, map[string]any{"scope": 7}), nil, false},
		{"a scope that is an array", syntheticToken(t, map[string]any{"scope": []string{"read:clients"}}), nil, false},
		{"a scope that is null", rawToken(`{"scope":null}`), nil, false},
		{"a scope claim with another case", rawToken(`{"SCOPE":"read:clients"}`), nil, false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, known := tokenScopes(test.token)

			assert.Equal(t, test.wantKnown, known)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestTokenScopes_ReturnsOnlyScopeNames(t *testing.T) {
	token := syntheticToken(t, map[string]any{
		"scope":         "read:clients",
		"client_secret": "synthetic-client-secret-value",
		"email":         "someone@example.com",
		"sub":           "auth0|synthetic",
	})

	got, known := tokenScopes(token)

	require.True(t, known)
	assert.Equal(t, []string{"read:clients"}, got)
}

type fakeTokens struct {
	token string
	err   error
}

func (f fakeTokens) Token(context.Context) (string, error) { return f.token, f.err }

func TestGrantedScopes(t *testing.T) {
	declared := []string{"read:clients", "read:logs"}

	held := syntheticToken(t, map[string]any{"scope": "read:users read:logs delete:everything read:clients"})
	none := syntheticToken(t, map[string]any{"scope": "read:users"})

	tests := []struct {
		name      string
		tokens    fakeTokens
		declared  []string
		want      []string
		wantKnown bool
	}{
		{"the scopes that the command declared and the session has", fakeTokens{token: held}, declared, []string{"read:clients", "read:logs"}, true},
		{"a scope that the command did not declare is not told", fakeTokens{token: held}, []string{"read:clients"}, []string{"read:clients"}, true},
		{"known and none of them", fakeTokens{token: none}, declared, []string{}, true},
		{"known and the command declared none", fakeTokens{token: held}, nil, []string{}, true},
		{"an opaque token", fakeTokens{token: "opaque"}, declared, nil, false},
		{"no token", fakeTokens{err: errors.New("no session")}, declared, nil, false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, known := grantedScopes(context.Background(), test.tokens, test.declared)

			assert.Equal(t, test.wantKnown, known)
			assert.Equal(t, test.want, got)
		})
	}
}

func TestPluginEnvironment_GrantedScopes(t *testing.T) {
	r := newRunEnv(t, fixtureCommands())

	command := plugins.Command{Name: pluginTestBin, Permissions: fixturePermissions(nil, grantedScopesVariable)}
	manifest := &plugins.Manifest{ID: pluginTestID, Version: "1.0.0", Commands: []plugins.Command{command}}

	root := &cobra.Command{Use: "auth0"}
	addPersistentFlags(root, r.cli)

	top := newPluginCommand(r.cli, root, pluginTestID, manifest)
	root.AddCommand(top)

	// The user sets the variable and the command declares it, which the validator
	// of the manifest would refuse. The CLI still decides its value.
	t.Setenv(grantedScopesVariable, "delete:everything")

	valueOf := func(env []string) (string, int) {
		var value string

		count := 0

		for _, entry := range env {
			if name, found, ok := strings.Cut(entry, "="); ok && strings.EqualFold(name, grantedScopesVariable) {
				value = found
				count++
			}
		}

		return value, count
	}

	t.Run("known", func(t *testing.T) {
		value, count := valueOf(environment(top, command, pluginTestTenant, nil, []string{"read:clients", "read:logs"}, true))

		assert.Equal(t, 1, count)
		assert.Equal(t, "read:clients read:logs", value)
	})

	t.Run("known and none", func(t *testing.T) {
		value, count := valueOf(environment(top, command, pluginTestTenant, nil, []string{}, true))

		assert.Equal(t, 1, count)
		assert.Empty(t, value)
	})

	t.Run("unknown is not set, and the value of the user does not take its place", func(t *testing.T) {
		_, count := valueOf(environment(top, command, pluginTestTenant, nil, nil, false))

		assert.Zero(t, count)
	})
}

func TestPluginRun_GrantedScopes(t *testing.T) {
	commands := []plugins.Command{{
		Name:        pluginTestBin,
		Description: "Check a tenant",
		Permissions: &plugins.Permissions{
			Scopes: []plugins.ScopePermission{
				{Name: "read:clients", Reason: "Reads applications."},
				{Name: "read:hooks", Reason: "Checks for Hooks.", Optional: true},
				{Name: "read:logs", Reason: "Reads logs.", Optional: true},
			},
			Hosts: []plugins.HostPermission{},
			Files: []plugins.FilePermission{},
			Env:   []plugins.EnvPermission{},
		},
	}}

	r := newRunEnv(t, commands)
	r.approve()

	// Run runs the plugin with a session that has the token, and returns the value
	// of the variable and whether the plugin has it.
	run := func(t *testing.T, token string) (string, bool) {
		t.Helper()

		r.Token = token

		require.NoError(t, r.exec("checkmate"))

		env := r.report(t).Env
		value, set := env[grantedScopesVariable]

		for name, entry := range env {
			assert.False(t, strings.Contains(entry, token), "the token must not be in the variable %s", name)
		}

		assert.False(t, strings.Contains(r.stdout.String()+r.stderr.String(), token), "the token must not be in the output")

		return value, set
	}

	t.Run("the scopes of the command that the session has", func(t *testing.T) {
		value, set := run(t, syntheticToken(t, map[string]any{"scope": "read:users read:logs delete:everything read:clients"}))

		require.True(t, set)
		assert.Equal(t, "read:clients read:logs", value, "the scopes of the session that the command did not declare are not told")
	})

	t.Run("known and none of them", func(t *testing.T) {
		value, set := run(t, syntheticToken(t, map[string]any{"scope": "read:users"}))

		require.True(t, set, "known and none is not the same as not known")
		assert.Empty(t, value)
	})

	t.Run("unknown", func(t *testing.T) {
		for name, token := range map[string]string{
			"an opaque token":  "session-token-1",
			"no scope claim":   syntheticToken(t, map[string]any{"sub": "user"}),
			"a scope as array": syntheticToken(t, map[string]any{"scope": []string{"read:clients"}}),
		} {
			t.Run(name, func(t *testing.T) {
				_, set := run(t, token)

				assert.False(t, set)
			})
		}
	})

	t.Run("a value of the user is not passed on", func(t *testing.T) {
		t.Setenv(grantedScopesVariable, "delete:everything")

		_, set := run(t, "session-token-1")

		assert.False(t, set, "unknown stays not set")

		value, set := run(t, syntheticToken(t, map[string]any{"scope": "read:clients"}))

		require.True(t, set)
		assert.Equal(t, "read:clients", value)
	})
}
