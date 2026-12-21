//go:build !windows

package proxy

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A named pipe at the path has no writer, so opening it for reading would wait
// for ever and the plugin would never start.
func TestTrustFile_ANamedPipeDoesNotHang(t *testing.T) {
	proxyPEM := userCertificate(t)

	dir := t.TempDir()
	proxyFile := filepath.Join(dir, "ca.pem")
	require.NoError(t, os.WriteFile(proxyFile, proxyPEM, 0o600))

	pipe := filepath.Join(t.TempDir(), "ca.pem")
	require.NoError(t, syscall.Mkfifo(pipe, 0o600))

	link := filepath.Join(t.TempDir(), "link.pem")
	require.NoError(t, os.Symlink(pipe, link))

	for name, userFile := range map[string]string{"a named pipe": pipe, "a link to a named pipe": link} {
		t.Run(name, func(t *testing.T) {
			done := make(chan string, 1)

			go func() {
				done <- trustFile(dir, "ca-ssl.pem", userFile, proxyPEM, proxyFile)
			}()

			select {
			case got := <-done:
				assert.Equal(t, proxyFile, got, "the plugin trusts the proxy alone")
			case <-time.After(2 * time.Second):
				t.Fatal("trustFile waited on a named pipe")
			}
		})
	}
}

func TestTrustFile_FollowsALinkToACertificateFile(t *testing.T) {
	proxyPEM := userCertificate(t)
	user := userCertificate(t)

	dir := t.TempDir()
	proxyFile := filepath.Join(dir, "ca.pem")
	require.NoError(t, os.WriteFile(proxyFile, proxyPEM, 0o600))

	target := filepath.Join(t.TempDir(), "bundle.pem")
	require.NoError(t, os.WriteFile(target, user, 0o664))
	require.NoError(t, os.Chmod(target, 0o664))

	link := filepath.Join(t.TempDir(), "link.pem")
	require.NoError(t, os.Symlink(target, link))

	got := trustFile(dir, "ca-ssl.pem", link, proxyPEM, proxyFile)

	assert.Equal(t, filepath.Join(dir, "ca-ssl.pem"), got)
	assert.Equal(t, 2, certificatesIn(t, got), "a link, and a file that its group can write to, are used")
}
