package store_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/plugins/registry"
	"github.com/auth0/auth0-cli/internal/plugins/registry/registrytest"
	"github.com/auth0/auth0-cli/internal/plugins/store"
)

func TestUpdate_Prereleases(t *testing.T) {
	tests := []struct {
		name string

		// Installed is the version that is installed first, and listed holds the
		// versions of the registry. The latest version is the last of listed.
		installed string
		listed    []string

		wantVersion string
		wantAction  store.Action
		wantPulled  []string
	}{
		{
			name:      "moves from one beta to the next",
			installed: "1.0.0-beta.1", listed: []string{"1.0.0-beta.1", "1.0.0-beta.2"},
			wantVersion: "1.0.0-beta.2", wantAction: store.ActionInstalled, wantPulled: []string{"1.0.0-beta.2"},
		},
		{
			name:      "compares the numbers of a prerelease as numbers",
			installed: "1.0.0-beta.2", listed: []string{"1.0.0-beta.2", "1.0.0-beta.10"},
			wantVersion: "1.0.0-beta.10", wantAction: store.ActionInstalled, wantPulled: []string{"1.0.0-beta.10"},
		},
		{
			name:      "moves from a beta to a release listed after it",
			installed: "1.0.0-beta.2", listed: []string{"1.0.0-beta.2", "1.0.0"},
			wantVersion: "1.0.0", wantAction: store.ActionInstalled, wantPulled: []string{"1.0.0"},
		},
		{
			name:      "moves from a beta to the release of a higher version",
			installed: "1.0.0-rc.1", listed: []string{"1.0.0-rc.1", "1.1.0"},
			wantVersion: "1.1.0", wantAction: store.ActionInstalled, wantPulled: []string{"1.1.0"},
		},
		{
			name:      "does not move from a release to a lower prerelease of the same version",
			installed: "1.0.0", listed: []string{"1.0.0", "1.0.0-rc.1"},
			wantVersion: "1.0.0", wantAction: store.ActionUnchanged,
		},
		{
			name:      "does not move from a release to a prerelease of an older version",
			installed: "1.0.0", listed: []string{"1.0.0", "0.9.0-beta.1"},
			wantVersion: "1.0.0", wantAction: store.ActionUnchanged,
		},
		{
			name:      "does not move from a beta to a lower beta",
			installed: "1.0.0-beta.2", listed: []string{"1.0.0-beta.2", "1.0.0-beta.1"},
			wantVersion: "1.0.0-beta.2", wantAction: store.ActionUnchanged,
		},
		{
			name:      "does nothing when the latest version is the installed beta",
			installed: "1.0.0-beta.1", listed: []string{"1.0.0-beta.1"},
			wantVersion: "1.0.0-beta.1", wantAction: store.ActionUnchanged,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newFixture(t)

			records := make([]registry.VersionRecord, 0, len(test.listed))
			for _, version := range test.listed {
				records = append(records, f.release(version))
			}

			index := f.index(records...)
			f.install(index, test.installed)

			result, err := f.store.Update(t.Context(), index, testID, store.Options{})

			require.NoError(t, err)
			assert.Equal(t, test.wantAction, result.Action)
			assert.Equal(t, test.wantVersion, result.Version)
			assert.Equal(t, test.wantVersion, f.activeVersion(t))

			pulled := map[string]bool{}
			for _, version := range test.wantPulled {
				pulled[version] = true
			}

			for _, version := range test.listed {
				if version == test.installed {
					continue
				}

				if pulled[version] {
					assert.Equal(t, 1, f.requests(version), "%s is downloaded", version)
				} else {
					assert.Zero(t, f.requests(version), "%s is not downloaded", version)
				}
			}
		})
	}
}

func TestInstall_ExactPrerelease(t *testing.T) {
	f := newFixture(t)
	index := f.index(f.release("1.0.0-beta.1"), f.release("1.0.0-beta.2"), f.release("1.0.0"))

	t.Run("an exact prerelease installs and pins", func(t *testing.T) {
		result := f.install(index, "1.0.0-beta.2")

		assert.Equal(t, store.Result{ID: testID, Version: "1.0.0-beta.2", Action: store.ActionInstalled, Pinned: true}, result)
		assert.Equal(t, "1.0.0-beta.2", f.activeVersion(t))
		assert.DirExists(t, f.versionDir("1.0.0-beta.2"))

		installed, err := f.store.List()
		require.NoError(t, err)
		require.Len(t, installed, 1)
		assert.Equal(t, "1.0.0-beta.2", installed[0].Active)
		assert.True(t, installed[0].Pinned)
	})

	t.Run("update all leaves the pinned prerelease alone and reports the newer version", func(t *testing.T) {
		results, err := f.store.UpdateAll(t.Context(), index, store.Options{})

		require.NoError(t, err)
		assert.Equal(t, []store.UpdateResult{{ID: testID, Skipped: true, Active: "1.0.0-beta.2", Available: "1.0.0"}}, results)
		assert.Equal(t, "1.0.0-beta.2", f.activeVersion(t))
		assert.Zero(t, f.requests("1.0.0"))
	})

	t.Run("update moves a pinned prerelease to the release and clears the pin", func(t *testing.T) {
		result, err := f.store.Update(t.Context(), index, testID, store.Options{})

		require.NoError(t, err)
		assert.Equal(t, store.Result{ID: testID, Version: "1.0.0", Previous: "1.0.0-beta.2", Action: store.ActionInstalled}, result)
	})

	t.Run("an exact lower prerelease installs and pins even when a release is active", func(t *testing.T) {
		result := f.install(index, "1.0.0-beta.1")

		assert.Equal(t, "1.0.0-beta.1", result.Version)
		assert.True(t, result.Pinned)
		assert.Equal(t, "1.0.0-beta.1", f.activeVersion(t))
	})

	t.Run("a prerelease that is not listed is not available", func(t *testing.T) {
		_, err := f.store.Install(t.Context(), index, testID, "1.0.0-beta.3", store.Options{})

		var notAvailable *store.NotAvailableError
		require.ErrorAs(t, err, &notAvailable)
		assert.Equal(t, []string{"1.0.0", "1.0.0-beta.2", "1.0.0-beta.1"}, notAvailable.Available)
		assert.Contains(t, err.Error(), "1.0.0 (latest), 1.0.0-beta.2, 1.0.0-beta.1")
	})
}

func TestInstall_RevokedPrerelease(t *testing.T) {
	f := newFixture(t)
	index := f.indexFrom(registrytest.NewIndexBuilder().
		AddPlugin(registrytest.NewPlugin(testID, f.release("1.0.0-beta.1"), f.release("1.0.0-beta.2"))).
		Revoke(testID, "1.0.0-beta.2", "Leaks the token."))

	_, err := f.store.Install(t.Context(), index, testID, "", store.Options{})

	var revoked *store.RevokedError
	require.ErrorAs(t, err, &revoked)
	assert.Equal(t, "1.0.0-beta.2", revoked.Version)
	assert.Zero(t, f.requests("1.0.0-beta.2"))
}
