package registry_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/theupdateframework/go-tuf/v2/metadata"

	"github.com/auth0/auth0-cli/internal/plugins/registry/registrytest"
)

// rootRoleShape is the number of keys and the threshold that the production root
// gives each role.
var rootRoleShape = map[string]struct{ keys, threshold int }{
	metadata.ROOT:      {keys: 3, threshold: 2},
	metadata.TARGETS:   {keys: 1, threshold: 1},
	metadata.SNAPSHOT:  {keys: 1, threshold: 1},
	metadata.TIMESTAMP: {keys: 1, threshold: 1},
}

// productionRootProblems returns what is wrong with a root that is about to be
// embedded in the CLI as the production root, one message for each problem, or
// nothing when the root can ship. The test root is the root that test builds
// trust, which the production root must have nothing in common with.
//
// The expiry is not checked. The embedded root stays version 1 for good, and a
// client starts from it after it expired as well, because it walks to the current
// root, whose expiry it does check. A check here would make every build fail once
// the first root is old.
func productionRootProblems(data, testRoot []byte) []string {
	root, err := metadata.Root().FromBytes(data)
	if err != nil {
		return []string{fmt.Sprintf("the root cannot be parsed: %v", err)}
	}

	var problems []string

	if root.Signed.Version != 1 {
		problems = append(problems, fmt.Sprintf("the root has version %d, and the embedded root must be version 1", root.Signed.Version))
	}

	if err := root.VerifyDelegate(metadata.ROOT, root); err != nil {
		problems = append(problems, fmt.Sprintf("the root is not signed by a threshold of its own root keys: %v", err))
	}

	if !root.Signed.ConsistentSnapshot {
		problems = append(problems, "the root does not use consistent snapshots")
	}

	roleOfKey := make(map[string]string)

	for _, name := range []string{metadata.ROOT, metadata.TARGETS, metadata.SNAPSHOT, metadata.TIMESTAMP} {
		// Go-tuf rejects a root that lacks one of the four roles.
		role := root.Signed.Roles[name]
		want := rootRoleShape[name]
		if len(role.KeyIDs) != want.keys || role.Threshold != want.threshold {
			problems = append(problems, fmt.Sprintf("the %s role has %d keys with a threshold of %d, and it must have %d with a threshold of %d", name, len(role.KeyIDs), role.Threshold, want.keys, want.threshold))
		}

		for _, id := range role.KeyIDs {
			public := id
			if key, found := root.Signed.Keys[id]; found {
				public = key.Value.PublicKey
			}

			if other, shared := roleOfKey[public]; shared && other != name {
				problems = append(problems, fmt.Sprintf("the key %s is used by the %s and the %s roles", id, other, name))
			}

			roleOfKey[public] = name
		}
	}

	return append(problems, testRootProblems(root, data, testRoot)...)
}

// testRootProblems returns what the root has in common with the test root, which
// is nothing when it can ship: the test root is public, so a root that equals it
// or shares a key with it would be trusted by whoever holds the test keys.
func testRootProblems(root *metadata.Metadata[metadata.RootType], data, testRoot []byte) []string {
	if string(data) == string(testRoot) {
		return []string{"the root is the test root"}
	}

	test, err := metadata.Root().FromBytes(testRoot)
	if err != nil {
		return []string{fmt.Sprintf("the test root cannot be parsed: %v", err)}
	}

	testKeys := make(map[string]bool)
	for id, key := range test.Signed.Keys {
		testKeys[id], testKeys[key.Value.PublicKey] = true, true
	}

	var problems []string

	for id, key := range root.Signed.Keys {
		if testKeys[id] || testKeys[key.Value.PublicKey] {
			problems = append(problems, fmt.Sprintf("the key %s is also a key of the test root", id))
		}
	}

	slices.Sort(problems)

	return problems
}

// editRoot returns a root where change was applied to the generic form of the
// document. The signatures are not made again, so the result no longer verifies.
func editRoot(t *testing.T, root []byte, change func(signed map[string]any)) []byte {
	t.Helper()

	var document map[string]any
	require.NoError(t, json.Unmarshal(root, &document))

	change(document["signed"].(map[string]any))

	edited, err := json.Marshal(document)
	require.NoError(t, err)

	return edited
}

// roleOf returns the role of a generic root document.
func roleOf(signed map[string]any, name string) map[string]any {
	return signed["roles"].(map[string]any)[name].(map[string]any)
}

func TestProductionRootProblems(t *testing.T) {
	test := registrytest.NewRepo(t).Root()

	good := registrytest.NewRepo(t)
	valid := good.Root()

	rotated := registrytest.NewRepo(t)
	rotated.RotateKey(registrytest.RoleTargets)

	expired := registrytest.NewRepo(t)
	expired.SetExpiry(registrytest.RoleRoot, time.Date(2020, time.January, 1, 0, 0, 0, 0, time.UTC))

	underSigned := registrytest.NewRepo(t)
	underSigned.SignRootWith(1)
	underSigned.SetExpiry(registrytest.RoleRoot, time.Date(2099, time.January, 1, 0, 0, 0, 0, time.UTC))

	// A test root with a key of the good root in it.
	sharesKey := editRoot(t, test, func(signed map[string]any) {
		editRoot(t, valid, func(own map[string]any) {
			for id, key := range own["keys"].(map[string]any) {
				signed["keys"].(map[string]any)[id] = key

				break
			}
		})
	})

	tests := []struct {
		name     string
		root     []byte
		testRoot []byte
		want     string
	}{
		{name: "a good root passes", root: valid, testRoot: test},
		{name: "a root that expired passes, because clients walk on from it", root: expired.Root(), testRoot: test},
		{name: "a root that cannot be parsed", root: []byte("not json"), testRoot: test, want: "cannot be parsed"},
		{name: "a root of version 2", root: rotated.File("2.root.json"), testRoot: test, want: "has version 2"},
		{name: "a root that its own keys do not sign", root: underSigned.Root(), testRoot: test, want: "not signed by a threshold of its own root keys"},
		{
			name: "a root without consistent snapshots",
			root: editRoot(t, valid, func(signed map[string]any) { signed["consistent_snapshot"] = false }),
			want: "does not use consistent snapshots", testRoot: test,
		},
		{
			name: "two root keys",
			root: editRoot(t, valid, func(signed map[string]any) {
				role := roleOf(signed, "root")
				role["keyids"] = role["keyids"].([]any)[:2]
			}),
			want: "the root role has 2 keys with a threshold of 2", testRoot: test,
		},
		{
			name: "a root threshold of 1",
			root: editRoot(t, valid, func(signed map[string]any) { roleOf(signed, "root")["threshold"] = 1 }),
			want: "the root role has 3 keys with a threshold of 1", testRoot: test,
		},
		{
			name: "a targets threshold of 2",
			root: editRoot(t, valid, func(signed map[string]any) { roleOf(signed, "targets")["threshold"] = 2 }),
			want: "the targets role has 1 keys with a threshold of 2", testRoot: test,
		},
		{
			name: "two snapshot keys",
			root: editRoot(t, valid, func(signed map[string]any) {
				role := roleOf(signed, "snapshot")
				role["keyids"] = append(role["keyids"].([]any), "unknown")
			}),
			want: "the snapshot role has 2 keys", testRoot: test,
		},
		{
			name: "a key shared by the targets and snapshot roles",
			root: editRoot(t, valid, func(signed map[string]any) {
				roleOf(signed, "snapshot")["keyids"] = roleOf(signed, "targets")["keyids"]
			}),
			want: "is used by the targets and the snapshot roles", testRoot: test,
		},
		{
			name: "a root key that is also the timestamp key",
			root: editRoot(t, valid, func(signed map[string]any) {
				roleOf(signed, "timestamp")["keyids"] = roleOf(signed, "root")["keyids"].([]any)[:1]
			}),
			want: "is used by the root and the timestamp roles", testRoot: test,
		},
		{name: "the test root", root: valid, testRoot: valid, want: "the root is the test root"},
		{name: "a root that shares a key with the test root", root: valid, testRoot: sharesKey, want: "is also a key of the test root"},
		{name: "a test root that cannot be parsed", root: valid, testRoot: []byte("not json"), want: "the test root cannot be parsed"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			problems := productionRootProblems(tc.root, tc.testRoot)

			if tc.want == "" {
				assert.Empty(t, problems)

				return
			}

			assert.True(t, slices.ContainsFunc(problems, func(problem string) bool { return strings.Contains(problem, tc.want) }), "want a problem with %q, got %q", tc.want, problems)
		})
	}
}
