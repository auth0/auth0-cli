package approvals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/auth0/auth0-cli/internal/plugins"
	"github.com/auth0/auth0-cli/internal/plugins/filelock"
)

const (
	// The name of the approvals file in the plugins directory.
	fileName = "approvals.json"

	// The name of the lock file that writers take. It is not the lock of the
	// store, because the store holds that one while it removes a plugin, which
	// calls RemoveAll.
	lockName = ".approvals.lock"

	// The only format of the approvals file this CLI reads.
	formatVersion = 1

	// The largest approvals file that is read or written.
	maxFileBytes = 1 << 20
)

var (
	// The form of a tenant domain before it is folded to lower case. It only
	// matches ASCII, so that folding cannot map another character onto a letter.
	tenantPattern = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

	hashPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

// renameFile replaces a file, which tests replace to make it fail.
var renameFile = plugins.Rename

// approval is what is stored for one plugin on one tenant.
type approval struct {
	PermissionsHash string    `json:"permissionsHash"`
	ApprovedAt      time.Time `json:"approvedAt"`
}

// table maps a tenant to a plugin ID to what was approved.
type table map[string]map[string]approval

// document is the content of approvals.json.
type document struct {
	FormatVersion int   `json:"formatVersion"`
	Tenants       table `json:"tenants"`
}

// path returns the location of the approvals file.
func (a *Approvals) path() string {
	return filepath.Join(a.Dir, fileName)
}

// checkDir returns an error unless the plugins directory is an absolute path. A
// relative or empty one would read and write approvals.json in whatever
// directory the command happens to run in.
func (a *Approvals) checkDir() error {
	if !filepath.IsAbs(a.Dir) {
		return fmt.Errorf("the plugins directory %q is not an absolute path", a.Dir)
	}

	return nil
}

// load reads the approvals. A missing file is an empty table. Anything else that
// is not a valid approvals file is an error that wraps ErrDamaged, and the file
// is left alone.
//
// It takes no lock, because the file is always replaced by a rename.
func (a *Approvals) load() (table, error) {
	if err := a.checkDir(); err != nil {
		return nil, err
	}

	data, err := plugins.ReadRegularFile(a.path(), plugins.ReadOptions{
		MaxBytes:               maxFileBytes,
		RejectWritableByOthers: true,
		RequireOwner:           true,
	})
	if errors.Is(err, fs.ErrNotExist) {
		return table{}, nil
	}

	if err != nil {
		return nil, a.damaged(err)
	}

	loaded, err := parse(data)
	if err != nil {
		return nil, a.damaged(err)
	}

	return loaded, nil
}

// damaged wraps the reason that the file cannot be used.
func (a *Approvals) damaged(reason error) error {
	return fmt.Errorf("%w (%s: %w), remove the file to start over, which asks for approval again", ErrDamaged, a.path(), reason)
}

// parse decodes and validates the content of the approvals file. Every key must
// be exactly one that the format has, in exactly that case, because the decoder
// of encoding/json would accept other cases and the keys of the file decide what
// is approved.
func parse(data []byte) (table, error) {
	var doc document

	if err := plugins.UnmarshalExact(data, &doc); err != nil {
		return nil, err
	}

	if doc.FormatVersion != formatVersion {
		return nil, fmt.Errorf("the format version is not %d, which is the only one this CLI reads", formatVersion)
	}

	// A null decodes without an error, to a map that is nil.
	if doc.Tenants == nil {
		return nil, errors.New("tenants: not an object")
	}

	for tenant, plugs := range doc.Tenants {
		if folded, err := foldTenant(tenant); err != nil || folded != tenant {
			return nil, fmt.Errorf("tenants[%q]: not a lower case tenant domain", tenant)
		}

		if plugs == nil {
			return nil, fmt.Errorf("tenants[%q]: not an object", tenant)
		}

		for id, stored := range plugs {
			if err := validateApproval(id, stored); err != nil {
				return nil, fmt.Errorf("tenants[%q][%q]: %w", tenant, id, err)
			}
		}
	}

	return doc.Tenants, nil
}

// validateApproval validates one approval, which is stored under id. An approval
// that is null in the file is the zero value here, and fails on its hash.
func validateApproval(id string, stored approval) error {
	if plugins.ValidateID(id) != nil {
		return errors.New("the key is not a plugin ID in the form registry/name")
	}

	if !hashPattern.MatchString(stored.PermissionsHash) {
		return errors.New("permissionsHash is not sha256: followed by a lowercase hex SHA-256")
	}

	return nil
}

// lock creates the plugins directory when it does not exist, or checks it when it
// does (see plugins.CheckPrivateDir), takes the lock that writers share, and
// returns the function that frees it. Approving needs it, because a consent is
// only as safe as the directory that holds it.
func (a *Approvals) lock(ctx context.Context) (release func(), err error) {
	if err := a.checkDir(); err != nil {
		return nil, err
	}

	if err := plugins.CheckPrivateDir(a.Dir); err != nil {
		return nil, err
	}

	return a.acquire(ctx)
}

// lockToRemove takes the lock that writers share, without checking who owns the
// plugins directory or who can write to it. Removing consent can only shrink it,
// and logging out or removing a plugin must still work when the CLI runs as
// another user, for example with sudo while HOME is still the home of the person.
// The directory must exist, which the caller checked.
func (a *Approvals) lockToRemove(ctx context.Context) (release func(), err error) {
	if err := a.checkDir(); err != nil {
		return nil, err
	}

	return a.acquire(ctx)
}

func (a *Approvals) acquire(ctx context.Context) (release func(), err error) {
	return filelock.Acquire(ctx, filepath.Join(a.Dir, lockName), ErrBusy)
}

// write replaces the approvals file with t, through a temporary file that is
// synced and then renamed, so that readers see either the old file or the new
// one, never a partial file. The caller must hold the lock, and must have loaded
// the table it changed under that lock.
func (a *Approvals) write(t table) error {
	data, err := json.MarshalIndent(document{FormatVersion: formatVersion, Tenants: t}, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to encode the plugin approvals: %w", err)
	}

	if len(data) > maxFileBytes {
		return fmt.Errorf("failed to write the plugin approvals: %w", plugins.ErrTooLarge)
	}

	temp, err := plugins.StageTempFile(a.Dir, fileName, data)
	if err != nil {
		return fmt.Errorf("failed to write the plugin approvals: %w", err)
	}

	if err := renameFile(temp, a.path()); err != nil {
		_ = os.Remove(temp)

		return fmt.Errorf("failed to write the plugin approvals: %w", err)
	}

	plugins.SyncDir(a.Dir)

	return nil
}
