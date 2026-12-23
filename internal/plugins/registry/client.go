package registry

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/theupdateframework/go-tuf/v2/metadata"

	"github.com/auth0/auth0-cli/internal/plugins"
	"github.com/auth0/auth0-cli/internal/plugins/filelock"
)

// The limits on what the client reads, so that a misbehaving registry cannot
// make the CLI use unbounded memory or disk.
const (
	maxIndexBytes    = 8 << 20
	maxMetadataBytes = 64 << 10
	maxStateBytes    = 16 << 10

	// The limit for a root.json, which is bigger than the other metadata because
	// it holds keys and the signatures of two sets of keys when it rotates them.
	// An ML-DSA-44 key and signature are a few kilobytes each, so a root can pass
	// the limit for other metadata.
	maxRootBytes = 512 << 10
)

// clockSkew is how far into the future the time of the last refresh may be,
// because the clock of the machine was a little off, before the index counts as
// stale.
const clockSkew = 5 * time.Minute

// maxCheckInterval is the longest that an index counts as fresh, whatever its
// policy says. The policy is part of the index, so whoever signs an index with a
// stolen key could otherwise keep clients from asking for the next one, and with
// it from the recovery of the registry, for as long as the format allows.
const maxCheckInterval = 7 * 24 * time.Hour

// lockFileName is the name of the file in the cache directory that processes
// lock while they refresh the registry.
const lockFileName = ".lock"

const (
	// The timeout of a single request of the default HTTP client.
	requestTimeout = 30 * time.Second

	// The number of redirects that a request follows at most.
	maxRedirects = 10
)

// defaultHTTPClient is used when a Client has no HTTP client. It honors the
// proxy settings of the environment, such as HTTPS_PROXY.
var defaultHTTPClient = &http.Client{
	Timeout:   requestTimeout,
	Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, TLSHandshakeTimeout: requestTimeout},
}

// Client fetches the index of a registry, verifies it and keeps a copy on disk.
//
// The registry is a TUF repository: the index is the one target, and signed
// metadata vouches for it. The index is only ever used after the metadata was
// verified against the root that the client trusts, and the schema, expiry and
// version of the index were checked. Apart from the lock file, nothing is
// written to Dir before all of those checks passed, and a failed refresh leaves
// the cache as it was.
type Client struct {
	Registry Registry

	// Root is the root.json that the chain of trust starts from. When it is nil,
	// the root that is embedded in the CLI is used, which is what every caller
	// but a test wants.
	Root []byte

	// HTTP is the client to fetch with. When it is nil, a client with a 30
	// second timeout that honors HTTPS_PROXY is used. Whatever the client is, it
	// follows redirects only to https URLs.
	HTTP *http.Client

	// Dir is where the cached index is kept, which is
	// <plugins dir>/registries/<name>.
	Dir string

	// Now returns the current time. When it is nil, time.Now is used.
	Now func() time.Time
}

// Status describes the cached index of a registry.
type Status struct {
	// LastRefresh is when the index was last downloaded and verified.
	LastRefresh time.Time

	// Stale is true when the index is older than the check interval of its
	// policy. Callers that install or update a plugin need an index that is not
	// stale.
	Stale bool

	// Warning explains in a sentence why the index is stale, and is empty when
	// there is nothing to warn about.
	Warning string

	// Runnable is true when plugins that are already installed may keep running,
	// which is when the index has not expired and was refreshed within the
	// offline grace period of its policy.
	Runnable bool
}

// NewClient returns a client for the registry that keeps its cache in dir and
// trusts the root embedded in the CLI.
func NewClient(registry Registry, dir string) *Client {
	return &Client{Registry: registry, Dir: dir}
}

// now returns the current time.
func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}

	return time.Now().UTC()
}

// Refresh downloads the signed metadata and the index, verifies them, and
// stores them. It always goes to the network. A cached root that no longer
// verifies is replaced by the roots that the registry serves, which are verified
// from the last cached root that is good.
//
// It returns the index only when the metadata verifies against the root that
// the client trusts, the index has the length and hash the metadata gives, it
// follows the format, has not expired, and is not older than an index that was
// accepted before. Otherwise it returns one of ErrNoTrustedKeys,
// ErrSignatureInvalid, ErrUnsupportedFormat, ErrInvalidIndex, ErrExpired,
// ErrRollback, ErrOffline or ErrBusy, and the cache is left as it was.
//
// Refreshes are serialized across processes by a lock on a file in Dir, which is
// held while the state is read, the metadata and the index are downloaded and
// verified, and the result is stored. Of two processes that refresh at the same
// time, the second waits for the first, so a process never replaces a newer index
// with an older one, and the files in the cache always belong together.
// Load does not take the lock unless the cache fails verification, see Load.
func (c *Client) Refresh(ctx context.Context) (*Index, error) {
	index, _, err := c.refresh(ctx)

	return index, err
}

// refresh is Refresh that also returns the state that was stored.
func (c *Client) refresh(ctx context.Context) (*Index, state, error) {
	if len(c.trustedRoot()) == 0 {
		return nil, state{}, ErrNoTrustedKeys
	}

	release, err := c.lock(ctx)
	if err != nil {
		return nil, state{}, err
	}
	defer release()

	// The lock is what keeps another process from storing an index between the
	// moment the state is read here and the moment the new index is stored, so a
	// single read of the state is enough. What was accepted before is what the
	// downloaded index must not be older than.
	before, err := c.readState()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, state{}, err
	}

	// A cached root that does not verify does not end the matter for a refresh,
	// unlike for Load. The roots before it are still vouched for, so the walk
	// starts from the last of those, goes over the network for the rest, and
	// persist replaces the files that were bad with what the walk accepted. Every
	// root of the walk is verified by go-tuf against the root before it, so
	// nothing is trusted that was not vouched for.
	chain, err := c.verifiedRoot()
	if err != nil && (!errors.Is(err, ErrSignatureInvalid) || chain.Root == nil) {
		return nil, state{}, err
	}

	now := c.now()

	accepted, err := c.fetchMetadata(ctx, chain, now)
	if err != nil {
		return nil, state{}, err
	}

	index, err := c.parseIndex(accepted.Index)
	if err != nil {
		return nil, state{}, err
	}

	if !index.Expires.After(now) {
		return nil, state{}, expiredError(index.Expires)
	}

	// A root that was seen is never forgotten, even when the file with it was lost.
	// Without this, whoever hides the newer roots could have the keys that they
	// replaced accepted again, and make the exception below apply a second time.
	if accepted.FinalRoot < before.RootVersion {
		return nil, state{}, rootRollbackError(accepted.FinalRoot, before.RootVersion)
	}

	// An index is never older than the highest version accepted before, with one
	// exception. A key that signs the index can be stolen, and the thief can sign
	// an index with a version so high that no honest index is ever newer. The
	// registry recovers by replacing the online keys in a new root, which is
	// signed by the root keys, so only the owners of the root keys can make one,
	// and the thief of an online key cannot. The highest version on record was accepted under keys
	// that the registry no longer vouches for, so it does not apply to an index
	// that the new keys sign. Metadata that the replaced keys signed does not
	// verify against the new root, so it cannot be served again.
	if index.Version < before.HighestVersion && !before.keysReplacedBy(accepted) {
		return nil, state{}, rollbackError(index.Version, before.HighestVersion)
	}

	current := state{
		HighestVersion: index.Version,
		LastRefresh:    now,
		TargetsKeys:    accepted.TargetsKeys,
		RootVersion:    accepted.FinalRoot,
	}

	if err := c.persist(accepted, current); err != nil {
		return nil, state{}, err
	}

	c.pruneRefs(index)

	return index, current, nil
}

// parseIndex is ParseIndex for an index that this registry served, which may
// only list plugins of its own registry.
func (c *Client) parseIndex(data []byte) (*Index, error) {
	index, err := ParseIndex(data)
	if err != nil {
		return nil, err
	}

	if problems := index.checkRegistry(c.Registry.Name); len(problems) > 0 {
		return nil, newInvalidError(indexFileName, problems)
	}

	return index, nil
}

// lock takes the lock that serializes refreshes of this cache, creating the
// cache directory and the lock file when they do not exist, and returns the
// function that frees it. A lock that stays busy is reported as ErrBusy,
// wrapping the error of the context when that is what ended the wait.
func (c *Client) lock(ctx context.Context) (release func(), err error) {
	if err := os.MkdirAll(c.Dir, cacheDirPerm); err != nil {
		return nil, fmt.Errorf("failed to create the registry directory: %w", err)
	}

	if err := os.Chmod(c.Dir, cacheDirPerm); err != nil {
		return nil, fmt.Errorf("failed to restrict the registry directory: %w", err)
	}

	return filelock.Acquire(ctx, filepath.Join(c.Dir, lockFileName), ErrBusy)
}

// Load reads the cached index from disk and verifies it again, because the
// cache is not trusted: it returns the index only when the cached roots and
// targets metadata still verify against the root that the client trusts, the
// index still has the length and hash that the targets metadata gives, and
// neither the root, the targets metadata nor the index has expired or is older
// than an index that was accepted before. It never goes to the network. The
// timestamp and the snapshot are short lived, so their expiry is not checked.
//
// It returns ErrNotCached when there is no complete cache. When something has
// expired it returns ErrExpired and no index, but the status is still filled in
// so that it can be shown, and it is not Runnable.
//
// Load does not take the lock while the cache verifies. When it does not, with
// ErrSignatureInvalid or ErrRollback, Load may have read the files while another
// process was replacing them, so it waits for that process to finish, as long
// as the lock timeout or ctx allow, and reads the cache once more. The result of
// the second read is the one that is returned.
//
// The lock is released before Load returns, so a caller must not hold it.
// Nothing that holds the lock calls Load: refresh reads the state with
// readState and never reads the cache with loadCached.
func (c *Client) Load(ctx context.Context) (*Index, Status, error) {
	index, current, err := c.loadCached()
	if errors.Is(err, ErrSignatureInvalid) || errors.Is(err, ErrRollback) {
		// Read the cache again while holding the lock, so that no refresh is
		// replacing its files. When the lock cannot be taken, the result of the
		// first read stands, because a cache that failed verification is not
		// trusted whether or not the failure could be explained.
		if release, lockErr := c.lock(ctx); lockErr == nil {
			index, current, err = c.loadCached()

			release()
		}
	}

	if index == nil {
		return nil, Status{}, err
	}

	status := c.status(index, current)
	if err != nil {
		// Signed metadata that expired means the registry has not been able to
		// vouch for the index for a while, so installed plugins must not run on it,
		// whatever the age of the cache.
		if errors.Is(err, ErrExpired) && status.Runnable {
			status.Runnable = false
			status.Warning = err.Error()
		}

		return nil, status, err
	}

	return index, status, nil
}

// EnsureFresh returns the cached index when it is recent enough, and refreshes
// it first when it is missing, expired, or older than the check interval of its
// policy.
//
// When the registry cannot be reached, which includes the deadline of ctx
// passing, but the cached index is still usable, it returns the cached index with
// Stale set and the reason in Warning, and no error. It does the same when the
// registry serves an older index or older metadata than what was accepted before,
// when the timestamp it serves has expired, which is how a registry that is no
// longer re-signed looks, and when another process holds the lock because it is
// already refreshing, in which case the cache is the index that process is about
// to replace. In none of these cases
// is the time of the last refresh advanced, so a registry that keeps failing, or
// keeps serving old data, makes the index unrunnable once the offline grace
// period has passed. The cached index is judged again after the refresh failed,
// so one that expired while the refresh was running is not returned: the error is
// ErrExpired and there is no index.
//
// Any other failure to refresh, a cancelled ctx among them, is returned as an
// error and never falls back to the cache, so a failed signature check or an
// expired root, snapshot or targets file, for example, is not hidden. Callers
// that install or update a plugin must require that Stale is false.
func (c *Client) EnsureFresh(ctx context.Context) (*Index, Status, error) {
	index, status, loadErr := c.Load(ctx)
	if loadErr == nil && !status.Stale {
		return index, status, nil
	}

	refreshed, current, err := c.refresh(ctx)
	if err == nil {
		return refreshed, c.status(refreshed, current), nil
	}

	switch {
	case !canUseCacheAfter(err):
		return nil, status, err
	case errors.Is(loadErr, ErrNotCached):
		return nil, status, err
	case loadErr != nil:
		return nil, status, fmt.Errorf("%w (the cached index cannot be used: %w)", err, loadErr)
	}

	// The refresh may have taken long enough for the index to expire, so what
	// the cache is worth is worked out again.
	status = c.status(index, state{LastRefresh: status.LastRefresh})
	if !index.Expires.After(c.now()) {
		return nil, status, fmt.Errorf("%w (the registry could not be refreshed: %v)", expiredError(index.Expires), err)
	}

	reason := err.Error()

	var frozen *timestampExpiredError

	switch {
	case errors.Is(err, ErrBusy):
		reason = "Another auth0 process is refreshing the registry"
	case errors.As(err, &frozen):
		// The index did not expire, the registry stopped signing, so the text of
		// the error would mislead.
		reason = fmt.Sprintf("The registry has not been re-signed since %s", frozen.expires.Format(time.RFC3339))
	}

	warning := fmt.Sprintf("%s (using the cached index from %s ago)", reason, describeAge(c.now().Sub(status.LastRefresh)))
	if !status.Runnable {
		warning = status.Warning + " " + warning
	}

	status.Warning = warning

	return index, status, nil
}

// canUseCacheAfter reports whether a verified cached index may stand in for the
// index that a failed refresh did not deliver, which is the case when the
// registry cannot be reached, serves an older index or older metadata, serves an
// expired timestamp, or is being refreshed by another process. A cancelled
// context is the caller giving up, so it does not count.
func canUseCacheAfter(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}

	var frozen *timestampExpiredError

	return errors.Is(err, ErrOffline) || errors.Is(err, ErrRollback) || errors.Is(err, ErrBusy) || errors.As(err, &frozen)
}

// status works out the status of an index that was last refreshed as current
// says.
func (c *Client) status(index *Index, current state) Status {
	policy := index.Policy.WithDefaults()
	now := c.now()
	age := now.Sub(current.LastRefresh)
	grace := time.Duration(policy.OfflineGraceDays) * 24 * time.Hour
	interval := min(time.Duration(policy.CheckIntervalHours)*time.Hour, maxCheckInterval)

	// A refresh that lies in the future would make the index look fresh for as
	// long as the clock stays behind it, so it counts as stale.
	status := Status{
		LastRefresh: current.LastRefresh,
		Stale:       age > interval || age < -clockSkew,
		Runnable:    index.Expires.After(now) && age <= grace,
	}

	switch {
	case status.Runnable && age < -clockSkew:
		status.Warning = "The registry index was refreshed at a time that has not come yet, so the clock may be wrong."
	case status.Runnable && status.Stale:
		status.Warning = fmt.Sprintf("The registry index was last refreshed %s ago.", describeAge(age))
	case !status.Runnable:
		status.Warning = fmt.Sprintf("The registry index was last refreshed %s ago, so installed plugins cannot run until it is refreshed.", describeAge(age))
	}

	return status
}

// Versions returns the versions of a plugin from the index. Versions that are
// listed in a separate file are downloaded from the path that the plugin's ref
// has, relative to the URL of the registry. The file is checked against the size
// limit, the hash pinned in the index and the same rules as the index itself.
// A file that passed is kept in the cache under its hash, and read from there
// the next time, after its hash was checked again.
//
// The plugin must come from an index that Refresh, Load or EnsureFresh returned.
func (c *Client) Versions(ctx context.Context, plugin Plugin) ([]VersionRecord, error) {
	if plugin.Ref == nil {
		return slices.Clone(plugin.Versions), nil
	}

	if cached, ok := c.readCachedRef(plugin.Ref); ok {
		return parseVersionsFile(cached, plugin.Latest, plugin.Ref.Path)
	}

	base, err := c.baseURL()
	if err != nil {
		return nil, err
	}

	// The query of the registry URL goes with the file, like it goes with the
	// metadata, because a mirror may need it to serve any file.
	target := base.ResolveReference(&url.URL{Path: plugin.Ref.Path})
	target.RawQuery = base.RawQuery

	data, err := c.get(ctx, target.String(), maxIndexBytes)
	if err != nil {
		return nil, err
	}

	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != plugin.Ref.SHA256 {
		return nil, fmt.Errorf("%w (%s has the hash %s and the index pins %s)", ErrHashMismatch, plugin.Ref.Path, got, plugin.Ref.SHA256)
	}

	records, err := parseVersionsFile(data, plugin.Latest, plugin.Ref.Path)
	if err != nil {
		return nil, err
	}

	c.storeRef(plugin.Ref, data)

	return records, nil
}

// baseURL returns the URL of the registry, which is the directory that holds the
// metadata, with a slash at the end of the path so that file names resolve
// against it. The query stays, because it has to go with every request.
func (c *Client) baseURL() (*url.URL, error) {
	base, err := url.Parse(c.Registry.URL)
	if err != nil {
		return nil, fmt.Errorf("%q is not a valid URL: %w", c.Registry.URL, err)
	}

	if !strings.HasSuffix(base.Path, "/") {
		base.Path += "/"
		base.RawPath = ""
	}

	base.Fragment = ""

	return base, nil
}

// httpClient returns the client to fetch with. It always checks redirects,
// whatever client was configured.
func (c *Client) httpClient() *http.Client {
	client := *defaultHTTPClient
	if c.HTTP != nil {
		client = *c.HTTP
	}

	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}

		return checkURL(req.URL.String())
	}

	return &client
}

// get downloads rawURL, which must be an https URL, and returns its body when
// the server answers 200 and the body is at most limit bytes. A body that is too
// big is reported as an invalid index.
func (c *Client) get(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	data, err := c.download(ctx, rawURL, limit)
	if errors.Is(err, plugins.ErrTooLarge) {
		return nil, newInvalidError(rawURL, []string{fmt.Sprintf("(root): larger than the allowed %d bytes", limit)})
	}

	return data, err
}

// download downloads rawURL, which must be an https URL, and returns its body
// when the server answers 200 and the body is at most limit bytes. A body that is
// too big is reported as plugins.ErrTooLarge.
func (c *Client) download(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	if err := checkURL(rawURL); err != nil {
		return nil, err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to prepare the request for %s: %w", rawURL, err)
	}

	response, err := c.httpClient().Do(request)
	if err != nil {
		// A timeout of the caller counts as an unreachable registry, like the
		// timeout of the HTTP client. A cancellation is the caller giving up, so it
		// is not reported as an unreachable registry.
		if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, ErrInsecureURL) {
			return nil, fmt.Errorf("failed to fetch %s: %w", rawURL, err)
		}

		return nil, fmt.Errorf("%w at %s: %w", ErrOffline, rawURL, err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w at %s: %w", ErrOffline, rawURL, &statusError{status: response.Status, code: response.StatusCode, url: rawURL})
	}

	data, err := plugins.ReadCapped(response.Body, limit)
	if err != nil && !errors.Is(err, plugins.ErrTooLarge) {
		return nil, fmt.Errorf("%w at %s: %w", ErrOffline, rawURL, err)
	}

	return data, err
}

// statusError is the error for an answer other than 200. It unwraps to the error
// that go-tuf recognizes, because go-tuf takes a 404 for a root that does not
// exist for the end of the chain of roots.
type statusError struct {
	status string
	code   int
	url    string
}

// Error returns the message of the error.
func (e *statusError) Error() string {
	return "the server answered " + e.status
}

// Unwrap returns the error of go-tuf for the status.
func (e *statusError) Unwrap() error {
	return &metadata.ErrDownloadHTTP{StatusCode: e.code, URL: e.url}
}

// notCachedOr turns the error of a missing cache file into ErrNotCached, and
// returns any other error as it is.
func notCachedOr(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotCached
	}

	return err
}

// expiredError returns an error that wraps ErrExpired.
func expiredError(expires time.Time) error {
	return fmt.Errorf("%w on %s", ErrExpired, expires.Format(time.RFC3339))
}

// rollbackError returns an error that wraps ErrRollback.
func rollbackError(version, highest int) error {
	return fmt.Errorf("%w (version %d is older than version %d)", ErrRollback, version, highest)
}

// rootRollbackError returns an error that wraps ErrRollback for a chain of roots
// that ends before the root that an index was accepted under.
func rootRollbackError(version, seen int64) error {
	return fmt.Errorf("%w (root version %d is older than root version %d)", ErrRollback, version, seen)
}

// describeAge describes a duration in whole days or hours.
func describeAge(age time.Duration) string {
	const day = 24 * time.Hour

	switch {
	case age >= 2*day:
		return fmt.Sprintf("%d days", age/day)
	case age >= 2*time.Hour:
		return fmt.Sprintf("%d hours", age/time.Hour)
	case age >= time.Hour:
		return "1 hour"
	default:
		return "less than an hour"
	}
}
