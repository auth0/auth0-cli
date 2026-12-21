package cli

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/plugins"
	"github.com/auth0/auth0-cli/internal/plugins/registry"
	"github.com/auth0/auth0-cli/internal/plugins/registry/registrytest"
)

// These cases run the fixture plugin through the real path of the CLI for the
// behaviors of the manifest and the proxy that a plugin such as bulk0 depends on:
// scope names with an underscore, a command that has no time limit, the grace
// period of a command, the headers that the proxy forwards, and the environment
// that the plugin gets. Each one starts from a manifest and a consent and ends
// with what the plugin saw.

// frameworkCommand returns a plugin with one root command that declares the
// scopes, the timeout and the grace period.
func frameworkCommand(timeout, grace string, scopes ...string) []plugins.Command {
	return []plugins.Command{{
		Name:        pluginTestBin,
		Description: "Check a tenant",
		Timeout:     timeout,
		GracePeriod: grace,
		Permissions: fixturePermissions(scopes),
	}}
}

func TestPluginConformance_UnderscoreScopes(t *testing.T) {
	commands := frameworkCommand("", "", "bulk_import:users", "read:bulk")

	table := func(builder *registrytest.IndexBuilder) {
		builder.SetScopeTable(registry.ScopeTable{FormatVersion: 1, Rules: []registry.ScopeRule{
			{Method: "GET", Path: "/api/v2/bulk/users", AnyOf: []string{"bulk_import:users"}},
			{Method: "GET", Path: "/api/v2/bulk/jobs", AnyOf: []string{"read:bulk"}},
			{Method: "GET", Path: "/api/v2/bulk/clients", AnyOf: []string{"bulk_import:clients"}},
		}})
	}

	token := syntheticToken(t, map[string]any{"scope": "read:bulk read:logs bulk_import:users bulk_import:clients"})

	t.Run("the plugin sees both names, sorted, in the granted scopes", func(t *testing.T) {
		r, _ := newConformanceEnv(t, commands, nil, table)
		r.Token = token

		require.NoError(t, r.exec(pluginTestBin))

		assert.Equal(t, "bulk_import:users read:bulk", r.report(t).Env["AUTH0_PLUGIN_GRANTED_SCOPES"])
	})

	tests := []struct {
		name       string
		path       string
		wantStatus int
		wantSent   bool
	}{
		{"a route that needs the scope with an underscore is allowed", "/api/v2/bulk/users", http.StatusOK, true},
		{"a route that needs the other declared scope is allowed", "/api/v2/bulk/jobs", http.StatusOK, true},
		{"a route that needs an underscore scope that was not declared is denied", "/api/v2/bulk/clients", http.StatusForbidden, false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			r, tenant := newConformanceEnv(t, commands, nil, table)
			r.Token = token

			require.NoError(t, r.callAs(test.path, pluginTestBin))

			assert.Equal(t, test.wantStatus, r.observed(t).Status)
			assert.Equal(t, test.wantSent, len(tenant.paths()) > 0, "the call that reached the tenant: %v", tenant.paths())
		})
	}
}

func TestPluginConformance_Timeout(t *testing.T) {
	// The registry gives a command with no timeout of its own one second, and the
	// plugin runs for two.
	policy := func(builder *registrytest.IndexBuilder) {
		builder.SetPolicy(registry.Policy{DefaultTimeout: "1s"})
	}

	tests := []struct {
		name        string
		timeout     string
		wantStop    bool
		wantMessage string
	}{
		{"a command with no timeout gets the one of the registry", "", true, "did not finish within 1s"},
		{"a command with a timeout of 1s is stopped", "1s", true, "did not finish within 1s"},
		{"a command with a timeout of none is not stopped", plugins.TimeoutNone, false, ""},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			r, tenant := newConformanceEnv(t, frameworkCommand(test.timeout, "", "read:clients"), nil, policy)

			started := time.Now()
			err := r.exec(pluginTestBin, "--mode=run-for", "--duration=2s", "--path=/api/v2/clients")

			if test.wantStop {
				require.Error(t, err)

				class, reason := reasonOf(err)
				assert.Equal(t, "plugin", class)
				assert.Equal(t, "plugin_timeout", reason)
				assert.Contains(t, err.Error(), test.wantMessage)
				assert.Less(t, time.Since(started), 30*time.Second)
				assert.Empty(t, tenant.paths(), "the plugin was stopped before it made its call")

				return
			}

			require.NoError(t, err)
			assert.GreaterOrEqual(t, time.Since(started), 2*time.Second, "the plugin ran to its end")
			assert.Equal(t, http.StatusOK, r.observed(t).Status, "the proxy still answers after the policy default has passed")
			assert.Equal(t, []string{"/api/v2/clients"}, tenant.paths())
		})
	}
}

func TestPluginConformance_GracePeriod(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a plugin on Windows cannot ignore the request to stop")
	}

	tests := []struct {
		name string
		// The gracePeriod of the command. The plugin is killed after it, or after
		// the default of 5s when there is none.
		grace string
		min   time.Duration
		max   time.Duration
	}{
		{"a command with a grace period of 2s is killed after it", "2s", 1500 * time.Millisecond, 4500 * time.Millisecond},
		{"a command with no grace period is killed after the default", "", 4500 * time.Millisecond, 20 * time.Second},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			r, _ := newConformanceEnv(t, frameworkCommand("", test.grace, "read:clients"), nil)

			guard := &interruptGuard{}
			ctx, cancel := context.WithCancel(withInterruptGuard(context.Background(), guard))

			defer cancel()

			marker := filepath.Join(t.TempDir(), "pid")
			done := make(chan error, 1)

			go func() { done <- r.execContext(ctx, pluginTestBin, "--mode=sleep-ignore-term", "--marker="+marker) }()

			pid := waitForMarker(t, marker)

			require.True(t, guard.interrupt())

			started := time.Now()

			cancel()

			err := <-done
			elapsed := time.Since(started)

			require.Error(t, err)
			assert.Equal(t, "plugin_interrupted", errorReason(err))
			assert.GreaterOrEqual(t, elapsed, test.min, "the plugin that ignores the request to stop lives until the grace period has passed")
			assert.Less(t, elapsed, test.max)
			assert.False(t, processAlive(pid), "the plugin must be gone")
		})
	}
}

func TestPluginConformance_ForwardedHeaders(t *testing.T) {
	r, tenant := newConformanceEnv(t, frameworkCommand("", "", "read:clients"), nil)

	require.NoError(t, r.exec(pluginTestBin, "--mode=call-headers", "--path=/api/v2/clients", "--headers=Idempotency-Key:key-123|X-Custom:not-forwarded"))

	assert.Equal(t, http.StatusOK, r.observed(t).Status)

	sent := tenant.sent()
	require.Len(t, sent, 1)

	assert.Equal(t, []string{"key-123"}, sent[0].header.Values("Idempotency-Key"), "the idempotency key reaches the tenant unchanged")
	assert.Empty(t, sent[0].header.Values("X-Custom"), "a header that is not on the allowlist is dropped")
}

func TestPluginConformance_Environment(t *testing.T) {
	commands := frameworkCommand("", "", "read:clients")

	t.Run("the plugin gets the five variables", func(t *testing.T) {
		r, _ := newConformanceEnv(t, commands, nil)

		require.NoError(t, r.exec(pluginTestBin))

		env := r.report(t).Env

		for _, name := range []string{
			"AUTH0_PLUGIN_DOMAIN", "AUTH0_PLUGIN_MANAGEMENT_TOKEN", "AUTH0_PLUGIN_CA_CERT", "SSL_CERT_FILE", "NODE_EXTRA_CA_CERTS",
		} {
			assert.NotEmpty(t, env[name], name)
		}

		assert.NotEqual(t, r.Token, env["AUTH0_PLUGIN_MANAGEMENT_TOKEN"], "the plugin never gets the session token")
	})

	t.Run("the certificate variables name one file that exists while the plugin runs", func(t *testing.T) {
		// A certificate file of the person who runs the test would make the proxy
		// build a bundle, and an empty value is the same as no value.
		t.Setenv("SSL_CERT_FILE", "")
		t.Setenv("NODE_EXTRA_CA_CERTS", "")

		r, _ := newConformanceEnv(t, commands, nil)

		require.NoError(t, r.exec(pluginTestBin, "--mode=env-files", "--vars=SSL_CERT_FILE,NODE_EXTRA_CA_CERTS,AUTH0_PLUGIN_CA_CERT"))

		var files map[string]struct {
			Path        string `json:"path"`
			Exists      bool   `json:"exists"`
			Certificate bool   `json:"certificate"`
		}

		require.NoError(t, json.Unmarshal(r.stdout.Bytes(), &files), r.stdout.String())
		require.Len(t, files, 3)

		want := files["AUTH0_PLUGIN_CA_CERT"].Path

		require.NotEmpty(t, want)
		assert.True(t, filepath.IsAbs(want), want)

		for name, file := range files {
			assert.Equal(t, want, file.Path, name)
			assert.True(t, file.Exists, "%s names a file that exists", name)
			assert.True(t, file.Certificate, "%s names a file with a certificate", name)
		}

		assert.NoFileExists(t, want, "the certificate of the run is removed when it ends")
	})

	t.Run("a certificate file of the user is kept next to the one of the proxy", func(t *testing.T) {
		userPEM := selfSignedPEM(t)
		userFile := filepath.Join(t.TempDir(), "user-ca.pem")

		require.NoError(t, os.WriteFile(userFile, userPEM, 0o600))

		t.Setenv("SSL_CERT_FILE", userFile)
		t.Setenv("NODE_EXTRA_CA_CERTS", "")

		r, _ := newConformanceEnv(t, commands, nil)

		require.NoError(t, r.exec(pluginTestBin, "--mode=env-files", "--vars=SSL_CERT_FILE,NODE_EXTRA_CA_CERTS,AUTH0_PLUGIN_CA_CERT"))

		var files map[string]struct {
			Path        string `json:"path"`
			Exists      bool   `json:"exists"`
			Certificate bool   `json:"certificate"`
			Content     string `json:"content"`
		}

		require.NoError(t, json.Unmarshal(r.stdout.Bytes(), &files), r.stdout.String())
		require.Len(t, files, 3)

		proxyCA := files["AUTH0_PLUGIN_CA_CERT"]

		require.True(t, proxyCA.Exists)
		require.NotEmpty(t, proxyCA.Content)
		assert.Equal(t, 1, strings.Count(proxyCA.Content, "BEGIN CERTIFICATE"), "the proxy certificate is alone in its file")
		assert.NotContains(t, proxyCA.Content, strings.TrimSpace(string(userPEM)), "the certificate of the user is not in the file of the proxy")

		bundle := files["SSL_CERT_FILE"]

		assert.True(t, filepath.IsAbs(bundle.Path), bundle.Path)
		assert.NotEqual(t, userFile, bundle.Path, "the file of the user is not changed, a bundle is made")
		assert.NotEqual(t, proxyCA.Path, bundle.Path)
		assert.True(t, bundle.Exists, "SSL_CERT_FILE names a file that exists")
		assert.True(t, bundle.Certificate, "SSL_CERT_FILE names a file with a certificate")
		assert.Contains(t, bundle.Content, strings.TrimSpace(string(userPEM)), "the bundle has the certificate of the user")
		assert.Contains(t, bundle.Content, strings.TrimSpace(proxyCA.Content), "the bundle has the certificate of the proxy")

		node := files["NODE_EXTRA_CA_CERTS"]

		assert.Equal(t, proxyCA.Path, node.Path, "a variable that the user did not set names the file of the proxy")

		assert.NoFileExists(t, bundle.Path, "the bundle is removed when the run ends")

		content, err := os.ReadFile(userFile)
		require.NoError(t, err)
		assert.Equal(t, userPEM, content, "the file of the user is left as it was")
	})
}

// selfSignedPEM returns a self-signed certificate in PEM form, as a certificate
// file of a person would hold.
func selfSignedPEM(t *testing.T) []byte {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "user test authority"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)

	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}
