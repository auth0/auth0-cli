package proxy

import (
	"bytes"
	"encoding/pem"
	"os"
	"path/filepath"

	"github.com/auth0/auth0-cli/internal/plugins"
)

// maxUserCABytes is the most of a certificate file of the user that the proxy
// reads. A bundle of the roots of a system is a few hundred kilobytes.
const maxUserCABytes = 4 << 20

// trustFile returns the file that a variable such as SSL_CERT_FILE points a
// plugin at. When the user has a certificate file in that variable, it is a file
// in dir with the certificates of the user and then the certificate of the proxy,
// so that the plugin still trusts what the user trusts. Otherwise, and whenever
// the file of the user cannot be used, it is the file of the proxy certificate
// alone, which is proxyFile. A file that cannot be used does not fail the run.
func trustFile(dir, name, userFile string, proxyPEM []byte, proxyFile string) string {
	if userFile == "" {
		return proxyFile
	}

	data, ok := readCertificates(userFile)
	if !ok {
		return proxyFile
	}

	if !bytes.HasSuffix(data, []byte("\n")) {
		data = append(data, '\n')
	}

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, append(data, proxyPEM...), 0o600); err != nil {
		return proxyFile
	}

	return path
}

// readCertificates reads a regular file of at most maxUserCABytes that has a PEM
// certificate in it. A link to a regular file is followed, and the file is not
// checked for who owns it or can write to it, as a bundle of certificates is
// usually owned by root and may be writable by its group. It is checked after it
// is opened, so a named pipe put at the path cannot make the open wait.
func readCertificates(path string) ([]byte, bool) {
	data, err := plugins.ReadRegularFile(path, plugins.ReadOptions{MaxBytes: maxUserCABytes, FollowLinks: true})
	if err != nil {
		return nil, false
	}

	for rest := data; ; {
		var block *pem.Block

		if block, rest = pem.Decode(rest); block == nil {
			return nil, false
		}

		if block.Type == "CERTIFICATE" {
			return data, true
		}
	}
}
