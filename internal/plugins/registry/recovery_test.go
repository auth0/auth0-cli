package registry_test

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/plugins/registry"
	"github.com/auth0/auth0-cli/internal/plugins/registry/registrytest"
)

// thiefVersion is the version of the index that a thief of the online keys
// signs, which no honest index will ever be newer than.
const thiefVersion = math.MaxInt32

// onlineRoles are the roles whose keys sign what the registry publishes, and
// which a registry has to replace after a theft.
var onlineRoles = []string{registrytest.RoleTargets, registrytest.RoleSnapshot, registrytest.RoleTimestamp}

// thiefFixture returns a fixture and a client that accepted version 1 of the
// index and then the index of the thief. It also returns the files of the cache
// before the thief's index was accepted.
func thiefFixture(t *testing.T) (*fixture, *registry.Client) {
	t.Helper()

	f := newFixture(t)
	client := f.client()

	_, err := client.Refresh(context.Background())
	require.NoError(t, err)

	f.publish(f.builder().SetVersion(thiefVersion))

	index, err := client.Refresh(context.Background())
	require.NoError(t, err)
	require.Equal(t, thiefVersion, index.Version)

	return f, client
}

// rotate replaces the keys of the roles in a new root for each, the way the
// owners of the root keys do.
func rotate(f *fixture, roles ...string) {
	for _, role := range roles {
		f.repo.RotateKey(role)
	}
}

// stateFile returns the content of the state file of the cache.
func stateFile(t *testing.T, f *fixture) map[string]any {
	t.Helper()

	var content map[string]any
	require.NoError(t, json.Unmarshal(f.readCache("state.json"), &content))

	return content
}

func TestRefresh_RecoversFromAStolenKey(t *testing.T) {
	tests := []struct {
		name  string
		roles []string
	}{
		{name: "every online key is replaced", roles: onlineRoles},
		{name: "only the targets key is replaced", roles: []string{registrytest.RoleTargets}},
		{name: "the targets key is replaced after a root key", roles: []string{registrytest.RoleRoot, registrytest.RoleTargets}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f, client := thiefFixture(t)
			stolen := stateFile(t, f)
			require.NotEmpty(t, stolen["targetsKeys"])

			rotate(f, test.roles...)
			f.publish(f.builder().SetVersion(3))

			index, err := client.Refresh(context.Background())
			require.NoError(t, err)
			assert.Equal(t, 3, index.Version)
			assert.Equal(t, 3, mustHighest(t, f), "the version of the thief no longer counts")

			recovered := stateFile(t, f)
			assert.NotEqual(t, stolen["targetsKeys"], recovered["targetsKeys"], "the keys of the new root are recorded")
			assert.Greater(t, recovered["rootVersion"], stolen["rootVersion"])

			loaded, _, err := client.Load(t.Context())
			require.NoError(t, err)
			assert.Equal(t, 3, loaded.Version)

			f.publish(f.builder().SetVersion(4))

			index, err = client.Refresh(context.Background())
			require.NoError(t, err)
			assert.Equal(t, 4, index.Version)

			// The protection is back: the new keys cannot go back either.
			f.publish(f.builder().SetVersion(2))

			_, err = client.Refresh(context.Background())
			require.ErrorIs(t, err, registry.ErrRollback)
			assert.Equal(t, 4, mustHighest(t, f))
		})
	}
}

func TestRefresh_RecoversWhenTheNewKeysStartOverWithLowerVersions(t *testing.T) {
	f := newFixture(t)
	client := f.client()

	_, err := client.Refresh(context.Background())
	require.NoError(t, err)

	// The thief signs metadata with high versions too, and the registry starts
	// over with its own counters under the new keys.
	f.repo.SetMetadataVersions(1_000_000, 1_000_000, 1_000_000)
	f.publish(f.builder().SetVersion(thiefVersion))

	_, err = client.Refresh(context.Background())
	require.NoError(t, err)

	rotate(f, onlineRoles...)
	f.repo.SetMetadataVersions(1, 1, 1)
	f.publish(f.builder().SetVersion(3))

	index, err := client.Refresh(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 3, index.Version)

	loaded, _, err := client.Load(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 3, loaded.Version)
}

func TestRefresh_NoRecoveryWhenNoTargetsKeyWasReplaced(t *testing.T) {
	tests := []struct {
		name  string
		roles []string
	}{
		{name: "the snapshot key", roles: []string{registrytest.RoleSnapshot}},
		{name: "the timestamp key", roles: []string{registrytest.RoleTimestamp}},
		{name: "the snapshot and timestamp keys", roles: []string{registrytest.RoleSnapshot, registrytest.RoleTimestamp}},
		{name: "a root key", roles: []string{registrytest.RoleRoot}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f, client := thiefFixture(t)

			rotate(f, test.roles...)
			f.publish(f.builder().SetVersion(3))

			before := f.cache()

			_, err := client.Refresh(context.Background())
			require.ErrorIs(t, err, registry.ErrRollback)
			assert.Equal(t, before, f.cache(), "the cache is left as it was")
		})
	}
}

func TestRefresh_StateWithoutKeysIsNeverReset(t *testing.T) {
	f, client := thiefFixture(t)

	// A state that an earlier version of the CLI wrote.
	state := stateFile(t, f)
	delete(state, "targetsKeys")
	delete(state, "rootVersion")

	data, err := json.Marshal(state)
	require.NoError(t, err)
	f.writeCache("state.json", data)

	rotate(f, onlineRoles...)
	f.publish(f.builder().SetVersion(3))

	before := f.cache()

	_, err = client.Refresh(context.Background())
	require.ErrorIs(t, err, registry.ErrRollback)
	assert.Equal(t, before, f.cache(), "the cache is left as it was")

	f.publish(f.builder().SetVersion(thiefVersion))

	_, err = client.Refresh(context.Background())
	require.NoError(t, err)

	stored := stateFile(t, f)
	assert.NotEmpty(t, stored["targetsKeys"], "the next refresh stores the keys")
	assert.NotZero(t, stored["rootVersion"])
}

func TestRefresh_ReplayedMetadataOfAReplacedKeyIsRefused(t *testing.T) {
	replay := func(f *fixture, files map[string][]byte) {
		for _, name := range []string{"timestamp.json", "2.snapshot.json", "2.targets.json"} {
			f.server.Set("/"+name, files[name])
		}
	}

	t.Run("before the client has seen the new root", func(t *testing.T) {
		f, client := thiefFixture(t)
		thief := f.repo.Files()

		rotate(f, onlineRoles...)
		f.publish(f.builder().SetVersion(3))
		replay(f, thief)

		before := f.cache()

		_, err := client.Refresh(context.Background())
		require.ErrorIs(t, err, registry.ErrSignatureInvalid)
		assert.Equal(t, before, f.cache())
	})

	t.Run("after the client recovered", func(t *testing.T) {
		f, client := thiefFixture(t)
		thief := f.repo.Files()

		rotate(f, onlineRoles...)
		f.publish(f.builder().SetVersion(3))

		_, err := client.Refresh(context.Background())
		require.NoError(t, err)

		replay(f, thief)

		before := f.cache()

		_, err = client.Refresh(context.Background())
		require.ErrorIs(t, err, registry.ErrSignatureInvalid)
		assert.Equal(t, before, f.cache())
		assert.Equal(t, 3, mustHighest(t, f))

		index, _, err := client.Load(t.Context())
		require.NoError(t, err)
		assert.Equal(t, 3, index.Version)
	})
}

func TestRefresh_HealsAfterAPartialStore(t *testing.T) {
	metadataFiles := []string{"index.json", "metadata/timestamp.json", "metadata/snapshot.json", "metadata/targets.json"}

	tests := []struct {
		name string

		// The files that are put back as they were before the refresh, which leaves
		// the others as the refresh stored them.
		revert []string

		// What Load does with the cache that is left.
		wantLoad error
	}{
		{name: "the new state and roots with the old metadata", revert: metadataFiles, wantLoad: registry.ErrSignatureInvalid},
		{name: "the new state, roots and metadata with the old index", revert: []string{"index.json"}, wantLoad: registry.ErrSignatureInvalid},
		{name: "the old state with the new files", revert: []string{"state.json"}, wantLoad: registry.ErrRollback},
		{name: "the old state and metadata with the new roots", revert: append([]string{"state.json"}, metadataFiles...), wantLoad: registry.ErrSignatureInvalid},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f, client := thiefFixture(t)
			old := f.cache()

			rotate(f, onlineRoles...)
			f.publish(f.builder().SetVersion(3))

			_, err := client.Refresh(context.Background())
			require.NoError(t, err)

			for _, name := range test.revert {
				f.writeCache(name, []byte(old[name]))
			}

			index, _, err := client.Load(t.Context())
			require.ErrorIs(t, err, test.wantLoad, "a cache that does not belong together is not used")
			assert.Nil(t, index)

			index, err = client.Refresh(context.Background())
			require.NoError(t, err)
			assert.Equal(t, 3, index.Version)
			assert.Equal(t, 3, mustHighest(t, f))

			index, _, err = client.Load(t.Context())
			require.NoError(t, err)
			assert.Equal(t, 3, index.Version)
		})
	}

	t.Run("the new state with the old files", func(t *testing.T) {
		f, client := thiefFixture(t)

		rotate(f, onlineRoles...)
		f.publish(f.builder().SetVersion(3))

		// The refresh stores the state first, and the files after it fail to be
		// replaced, and also to be put back.
		var failed bool

		restore := registry.SetRenameFile(func(oldPath, newPath string) error {
			failed = failed || filepath.Base(newPath) == "2.root.json"
			if failed {
				return errors.New("interrupted")
			}

			return os.Rename(oldPath, newPath)
		})

		_, err := client.Refresh(context.Background())

		restore()
		require.Error(t, err)
		assert.Equal(t, 3, mustHighest(t, f), "the new state is in place")

		// The state is already the one of the recovery, so the index of the thief
		// must not be used, and must not pass for one that was just refreshed.
		_, _, err = client.Load(t.Context())
		require.ErrorIs(t, err, registry.ErrRollback)

		index, _, err := client.EnsureFresh(context.Background())
		require.NoError(t, err)
		assert.Equal(t, 3, index.Version)

		index, _, err = client.Load(t.Context())
		require.NoError(t, err)
		assert.Equal(t, 3, index.Version)
	})
}

// Whoever hides the newer roots must not get the keys that they replaced accepted
// again, not even when the file with the newer root was lost on this machine.
func TestRefresh_ARootThatWasSeenIsNotForgotten(t *testing.T) {
	f := newFixture(t)
	client := f.client()

	f.publish(f.builder().SetVersion(1))
	_, err := client.Refresh(context.Background())
	require.NoError(t, err)

	// The registry as it is before the keys are replaced.
	old := f.repo.Files()

	rotate(f, onlineRoles...)
	f.publish(f.builder().SetVersion(2))
	_, err = client.Refresh(context.Background())
	require.NoError(t, err)

	seen := stateFile(t, f)["rootVersion"]

	require.NoError(t, os.RemoveAll(filepath.Join(f.dir, "roots")))
	serveOnly(f, old)

	_, err = client.Refresh(context.Background())
	require.ErrorIs(t, err, registry.ErrRollback)
	assert.Equal(t, 2, mustHighest(t, f))
	assert.InDelta(t, 4, seen, 0, "each of the three replaced keys made a root")
	assert.Equal(t, seen, stateFile(t, f)["rootVersion"])
}

// serveOnly makes the server answer with these files and with 404 for every
// other file of the repository.
func serveOnly(f *fixture, files map[string][]byte) {
	for name := range f.repo.Files() {
		if _, ok := files[name]; !ok {
			f.server.Fail("/"+name, http.StatusNotFound)
		}
	}

	for name, data := range files {
		f.server.Set("/"+name, data)
	}
}
