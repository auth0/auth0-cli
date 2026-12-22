package proxy

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// userCertificate returns the PEM of a certificate that is not the one of the
// proxy, as a certificate authority of a user would be.
func userCertificate(t *testing.T) []byte {
	t.Helper()

	_, certPEM, err := newCertificate(time.Now())
	require.NoError(t, err)

	return certPEM
}

// certificatesIn returns how many certificates the file has.
func certificatesIn(t *testing.T, path string) int {
	t.Helper()

	data, err := os.ReadFile(path)
	require.NoError(t, err)

	pool := x509.NewCertPool()
	require.True(t, pool.AppendCertsFromPEM(data))

	count := 0

	for rest := data; ; {
		var block *pem.Block

		if block, rest = pem.Decode(rest); block == nil {
			return count
		}

		count++
	}
}

func TestTrustFile(t *testing.T) {
	proxyPEM := userCertificate(t)
	user := userCertificate(t)

	write := func(t *testing.T, name string, data []byte) string {
		t.Helper()

		path := filepath.Join(t.TempDir(), name)
		require.NoError(t, os.WriteFile(path, data, 0o600))

		return path
	}

	tests := []struct {
		name     string
		userFile func(t *testing.T) string
		combined bool
	}{
		{name: "no variable set", userFile: func(*testing.T) string { return "" }},
		{name: "a file with a certificate", userFile: func(t *testing.T) string { return write(t, "ca.pem", user) }, combined: true},
		{
			name:     "a file with no newline at the end",
			userFile: func(t *testing.T) string { return write(t, "ca.pem", []byte(strings.TrimSpace(string(user)))) },
			combined: true,
		},
		{name: "a file that does not exist", userFile: func(t *testing.T) string { return filepath.Join(t.TempDir(), "missing.pem") }},
		{name: "a directory", userFile: func(t *testing.T) string { return t.TempDir() }},
		{name: "a file with no certificate", userFile: func(t *testing.T) string { return write(t, "ca.pem", []byte("not a certificate")) }},
		{
			name: "a file that is too large",
			userFile: func(t *testing.T) string {
				return write(t, "ca.pem", append(slices.Clone(user), make([]byte, maxUserCABytes)...))
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			proxyFile := filepath.Join(dir, "ca.pem")
			require.NoError(t, os.WriteFile(proxyFile, proxyPEM, 0o600))

			got := trustFile(dir, "ca-ssl.pem", test.userFile(t), proxyPEM, proxyFile)

			if !test.combined {
				assert.Equal(t, proxyFile, got, "the plugin trusts the proxy alone")

				return
			}

			assert.Equal(t, filepath.Join(dir, "ca-ssl.pem"), got)
			assert.Equal(t, 2, certificatesIn(t, got))

			data, err := os.ReadFile(got)
			require.NoError(t, err)
			assert.True(t, strings.HasSuffix(string(data), string(proxyPEM)), "the certificate of the proxy is in it")
			assert.True(t, strings.HasPrefix(string(data), strings.TrimSpace(string(user))), "the certificate of the user comes first")

			if runtime.GOOS != "windows" {
				info, err := os.Stat(got)
				require.NoError(t, err)
				assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
			}
		})
	}
}

func TestProxy_Env_KeepsTheCertificatesOfTheUser(t *testing.T) {
	user := userCertificate(t)

	sslFile := filepath.Join(t.TempDir(), "ssl.pem")
	require.NoError(t, os.WriteFile(sslFile, user, 0o600))

	getenv := func(name string) string {
		if name == "SSL_CERT_FILE" {
			return sslFile
		}

		return ""
	}

	e := startProxy(t, nil, okJSON, func(c *Config) { c.Getenv = getenv })
	env := e.proxy.Env()

	ca := envValue(t, env, "AUTH0_PLUGIN_CA_CERT")

	assert.Equal(t, 1, certificatesIn(t, ca), "the variable of the proxy has its certificate alone")
	assert.Equal(t, 2, certificatesIn(t, envValue(t, env, "SSL_CERT_FILE")), "the variable of the user also has the certificate of the user")
	assert.Equal(t, ca, envValue(t, env, "NODE_EXTRA_CA_CERTS"), "a variable the user did not set has the proxy certificate alone")

	// It is removed with the rest when the proxy closes.
	combined := envValue(t, env, "SSL_CERT_FILE")

	require.NoError(t, e.proxy.Close())
	assert.NoFileExists(t, combined)
}
