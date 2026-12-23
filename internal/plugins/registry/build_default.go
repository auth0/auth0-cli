//go:build !plugintest

package registry

import (
	"embed"
)

// allowLoopbackHTTP is false in every build except one made with the plugintest
// tag, so a registry or a plugin file can only be fetched over https.
const allowLoopbackHTTP = false

// trustedFS holds the TUF root that ships with the CLI. The directory also holds
// a README, so that it exists in a build that embeds no root yet.
//
// TODO(DXCDT-2611): Before the first release that ships the plugin framework,
// add the production root as trusted/root.json. It is the version 1 root of the
// registry: 3 root keys with a threshold of 2, and one key each for the targets,
// snapshot and timestamp roles, with consistent snapshots. Document the key
// ceremony in the release process. The beta release workflow warns while the root
// is missing, and checks it with the tests named TestEmbeddedRoot once it is
// there. Set AUTH0_CLI_REQUIRE_REGISTRY_ROOT there to block instead. Until then
// every verification fails with ErrNoTrustedKeys, which is the safe default.
//
//go:embed trusted
var trustedFS embed.FS

// trustedRootPath is the path of the root in trustedFS.
const trustedRootPath = "trusted/root.json"

// productionRoot returns the root that is embedded in the CLI, or nil when the
// build embeds none.
func productionRoot() []byte {
	data, err := trustedFS.ReadFile(trustedRootPath)
	if err != nil {
		return nil
	}

	return data
}

// embeddedRoot returns the root that this build of the CLI trusts, which is the
// production root and nothing else.
func embeddedRoot() []byte {
	return productionRoot()
}
