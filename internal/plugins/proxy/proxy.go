// Package proxy runs the loopback HTTPS proxy that a plugin process uses to call
// the Auth0 Management API.
//
// The plugin never receives the access token of the user or machine session. It
// gets a per-run secret instead, and the proxy swaps the secret for the real
// token on the calls it forwards. The proxy only forwards the calls that the
// invoked command declared scopes for, removes secret fields from every response,
// and denies everything else, so a plugin cannot reach more than it asked the
// user to approve.
package proxy

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/auth0/auth0-cli/internal/plugins"
)

// userAgentProduct is the name in the product token that the proxy adds to the
// user agent of the calls it forwards.
const userAgentProduct = "auth0-cli-plugin"

// The limits on what the proxy accepts, buffers and waits for.
const (
	maxRequestBody    = 10 << 20
	maxResponseBody   = 32 << 20
	upstreamTimeout   = 60 * time.Second
	readHeaderTimeout = 10 * time.Second
	readTimeout       = 60 * time.Second
	idleTimeout       = 60 * time.Second
	maxHeaderBytes    = 64 << 10
	shutdownTimeout   = 2 * time.Second

	// The in-flight calls are how many calls the proxy works on at once. The
	// others wait, so that a plugin cannot use up the memory of the CLI with
	// buffered bodies.
	maxInFlight = 16

	// The refreshes are how often the proxy asks the token source for a new
	// token in one run.
	maxRefreshes = 3

	// The long run refresh interval is the least time between the start of one
	// refresh and the start of the next in a long run, which has no cap on the
	// count of refreshes.
	longRunRefreshInterval = time.Minute

	// The failed renewals are how many renewals in a row may fail in a long run
	// before the plugin gets session_expired instead of a request to retry.
	maxFailedRenewals = 5
)

// requestHeaders are the headers of a request that are forwarded. Every other
// header is dropped, which removes method override headers, cookies, forwarded
// addresses, the Authorization header of the plugin, and the stripped header,
// which only goes from the proxy to the plugin.
var requestHeaders = []string{"Accept", "Content-Type", "User-Agent", "Auth0-Client", "Idempotency-Key"}

// droppedResponseHeaders are the headers of a response that are never passed on.
// Content-Length and Content-Encoding are replaced because the body is rewritten.
var droppedResponseHeaders = []string{
	"Set-Cookie", "Set-Cookie2", "Content-Length", "Content-Encoding",
	"Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
	"Proxy-Connection", "Te", "Trailer", "Transfer-Encoding", "Upgrade",
}

// TokenSource supplies the access token of the session that the proxy calls the
// Management API with.
type TokenSource interface {
	// Token returns the current access token. It MUST NOT block: the proxy calls
	// it directly, and under its refresh mutex, so it has to return the token it
	// has without waiting for anything, such as a renewal.
	Token(ctx context.Context) (string, error)

	// Refresh gets a new access token after the current one was rejected. It
	// returns ErrReloginRequired when the session cannot be renewed without the
	// user. It MUST return promptly when ctx is done. The proxy stops waiting for
	// a call after the upstream timeout even if the method does not return, and
	// then discards what the method returns late. It does not call Refresh again
	// while an earlier call has not returned.
	Refresh(ctx context.Context) (string, error)
}

// Config is what Start needs to run a proxy.
type Config struct {
	// PluginID names the plugin in messages.
	PluginID string

	// Domain is the tenant domain. It must be a bare host name.
	Domain string

	// Tokens supplies the access token that replaces the secret of the plugin.
	Tokens TokenSource

	// Policy says which calls a scope allows and which fields are secret.
	Policy *Policy

	// Scopes are the scopes that the invoked command declared. A call is only
	// forwarded when one of them allows it, so no scopes means no calls.
	Scopes []string

	// DevPolicyFile is the dev policy of a linked build, when it is the source of
	// Policy. It only changes the summary of denied calls, which then says how to
	// fix the file. It is empty for an installed plugin.
	DevPolicyFile string

	// Dir is the directory in which the proxy makes its own directory for the
	// certificate. An empty Dir means the temporary directory of the system.
	Dir string

	// Transport reaches the tenant. It is meant for tests. A nil Transport is a
	// copy of the default transport that only speaks HTTP/1.1.
	Transport http.RoundTripper

	// LongRun is true for a command that may run with no time limit. The proxy
	// then has no cap on how many times it refreshes the token in the run, and
	// refreshes at most once in longRunRefreshInterval instead, so that a tenant
	// that keeps answering 401 is still not hammered. Otherwise the proxy
	// refreshes at most maxRefreshes times in the run.
	LongRun bool

	// Getenv reads the CA variables of the environment of the CLI, which are
	// SSL_CERT_FILE and NODE_EXTRA_CA_CERTS. A plugin that is given the proxy
	// certificate in one of them also gets the certificates that the user has in
	// it. A nil Getenv is os.Getenv.
	Getenv func(string) string

	// The read timeout is the time a request may take to be read, which tests
	// shorten. Zero is readTimeout.
	readTimeout time.Duration
}

// Proxy is a running proxy. Stop it with Close.
type Proxy struct {
	pluginID  string
	domain    string
	tokens    TokenSource
	policy    *Policy
	scopes    map[string]struct{}
	transport http.RoundTripper

	// The owned transport is the transport the proxy built itself, which is the
	// only one it closes. It is nil when the caller supplied the transport.
	owned *http.Transport

	// The slots hold one entry for every call in flight.
	slots chan struct{}

	// The timeout is how long one request to the tenant, or one call to the token
	// source, may take. It is the upstream timeout, which tests shorten.
	timeout time.Duration

	// The read timeout is how long the body of a request may take to be read.
	readTimeout time.Duration

	// The user agent is the product token that the proxy adds to the user agent
	// of every call, so that the logs of the tenant say which plugin made it.
	userAgent string

	// The secret is what the plugin sends as its bearer token.
	secret string

	// The address is that of the listener, which is also the Host that requests
	// must carry.
	addr   string
	server *http.Server
	dir    string
	caPath string

	// The trust files are what SSL_CERT_FILE and NODE_EXTRA_CA_CERTS point the
	// plugin at. Each is the certificate of the proxy alone, or that and the
	// certificates that the user has in the variable of the same name.
	sslCertFile string
	nodeCAFile  string

	denials denialLog

	// The refresh mutex guards the count of refreshes and the refresh in flight.
	// It is never held while waiting for Refresh, which runs on a goroutine of its
	// own. It is held for a call to Token, which does not block.
	refreshMu sync.Mutex
	refreshes int

	// The long run flag is set for a command with no time limit, and the last
	// refresh is when the latest refresh started. They only matter in a long run.
	longRun     bool
	lastRefresh time.Time

	// The relogin flag is set once the token source said that the session cannot
	// be renewed without the user, and then every rejected call gets
	// session_expired at once. The failed renewals count the renewals in a row that
	// failed in a long run, so that a failure that never passes, such as a deleted
	// client, ends in session_expired and not in retries for days.
	reloginNeeded  bool
	failedRenewals int

	// The now function is the clock of the long run interval, which tests replace.
	now func() time.Time

	// The refresh in flight is the one call to Refresh that has not returned, or
	// nil. The proxy keeps at most one, so that a source that hangs is not asked
	// again while it is still working on the last call, which could use up a
	// refresh token that rotates.
	inflight *refreshCall

	// The stop function ends the watch on the context of Start.
	stop      func() bool
	closeOnce sync.Once
	closeErr  error
}

// Start starts a proxy on a loopback port and returns it. The proxy stops when
// ctx ends or when Close is called. It returns ErrNoScopeTable or
// ErrNoSecretFields when the policy cannot keep a plugin within its scopes, and
// ErrInvalidDomain when the domain is not a host name.
func Start(ctx context.Context, cfg Config) (*Proxy, error) {
	domain, err := checkDomain(cfg.Domain)
	if err != nil {
		return nil, err
	}

	if err := cfg.Policy.usable(); err != nil {
		return nil, err
	}

	if cfg.Tokens == nil || cfg.PluginID == "" {
		return nil, errors.New("the proxy needs a plugin ID and a token source")
	}

	secret, err := newSecret()
	if err != nil {
		return nil, err
	}

	cert, certPEM, err := newCertificate(time.Now())
	if err != nil {
		return nil, err
	}

	dir, err := os.MkdirTemp(cfg.Dir, "auth0-plugin-")
	if err != nil {
		return nil, fmt.Errorf("failed to create the directory for the proxy certificate: %w", err)
	}

	caPath := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(caPath, certPEM, 0o600); err != nil {
		_ = os.RemoveAll(dir)

		return nil, fmt.Errorf("failed to write the proxy certificate: %w", err)
	}

	getenv := cfg.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = os.RemoveAll(dir)

		return nil, fmt.Errorf("failed to listen on the loopback address: %w", err)
	}

	readLimit := cfg.readTimeout
	if readLimit <= 0 {
		readLimit = readTimeout
	}

	p := &Proxy{
		pluginID:  cfg.PluginID,
		domain:    domain,
		tokens:    cfg.Tokens,
		policy:    cfg.Policy,
		scopes:    make(map[string]struct{}, len(cfg.Scopes)),
		transport: cfg.Transport,
		slots:     make(chan struct{}, maxInFlight),
		timeout:   upstreamTimeout,
		longRun:   cfg.LongRun,
		now:       time.Now,
		secret:    secret,
		addr:      listener.Addr().String(),
		dir:       dir,
		caPath:    caPath,

		readTimeout: readLimit,
		userAgent:   userAgentProduct + "/" + productVersion(cfg.PluginID),
		sslCertFile: trustFile(dir, "ca-ssl.pem", getenv("SSL_CERT_FILE"), certPEM, caPath),
		nodeCAFile:  trustFile(dir, "ca-node.pem", getenv("NODE_EXTRA_CA_CERTS"), certPEM, caPath),
	}

	p.denials.devPolicyFile = cfg.DevPolicyFile

	for _, scope := range cfg.Scopes {
		p.scopes[scope] = struct{}{}
	}

	if p.transport == nil {
		p.owned = newTransport()
		p.transport = p.owned
	}

	p.server = &http.Server{
		Handler:           http.HandlerFunc(p.serve),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readLimit,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		ErrorLog:          log.New(io.Discard, "", 0),

		// An empty map turns HTTP/2 off, so that one parser sees every request.
		TLSNextProto: map[string]func(*http.Server, *tls.Conn, http.Handler){},
	}

	tlsListener := tls.NewListener(listener, &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
		NextProtos:   []string{"http/1.1"},
	})

	go func() { _ = p.server.Serve(tlsListener) }()

	p.stop = context.AfterFunc(ctx, func() { _ = p.shutdown() })

	return p, nil
}

// Env returns the environment variables that point a plugin at the proxy: the
// address and the secret to call it with, and the certificate to trust, which
// is passed in the variables that Go, Node and Bun read their extra roots from.
// When the user has a file in SSL_CERT_FILE or NODE_EXTRA_CA_CERTS, the plugin
// gets a copy of it with the certificate of the proxy added, so that it does not
// lose the certificate authority of the user for the hosts that it reaches
// without the proxy.
func (p *Proxy) Env() []string {
	return []string{
		"AUTH0_PLUGIN_DOMAIN=" + p.addr,
		"AUTH0_PLUGIN_MANAGEMENT_TOKEN=" + p.secret,
		"SSL_CERT_FILE=" + p.sslCertFile,
		"NODE_EXTRA_CA_CERTS=" + p.nodeCAFile,
		"AUTH0_PLUGIN_CA_CERT=" + p.caPath,
	}
}

// Summary returns what was denied, or an empty string when nothing was: a first
// line and then one indented line for each call. It counts the calls the proxy
// denied for a missing scope and, apart from them, the calls that Auth0 refused
// with a 401 or a 403, which says apart the ones that lack a scope, and the calls
// that the proxy rejected for another reason. No line is wrapped.
func (p *Proxy) Summary() string {
	return p.denials.summaryAt(p.pluginID, 0)
}

// SummaryAt is Summary with the lines wrapped to width cells, a call keeping its
// indent. The caller passes the width that is left after any prefix that it writes
// before the text, and indents the lines after the first by the width of that
// prefix. A width of 0 or less means no wrapping.
func (p *Proxy) SummaryAt(width int) string {
	return p.denials.summaryAt(p.pluginID, width)
}

// DeniedCalls returns the different calls that the proxy denied, in the order
// they first happened, and then the ones that Auth0 refused, each with how often.
// At most 20 of each are kept, and the rest are only counted in the summary.
// It is a copy, safe to call while the proxy runs and after Close, and it is
// empty but not nil when no call was denied.
func (p *Proxy) DeniedCalls() []DeniedCall {
	return p.denials.deniedCalls()
}

// Close stops the proxy, closes the idle connections of the transport it built
// and removes its certificate. It is safe to call twice.
func (p *Proxy) Close() error {
	p.stop()

	return p.shutdown()
}

// shutdown does the work of Close once, whether the context ended or Close was
// called.
func (p *Proxy) shutdown() error {
	p.closeOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()

		if err := p.server.Shutdown(ctx); err != nil {
			_ = p.server.Close()
		}

		// A transport that the caller supplied is the caller's to close.
		if p.owned != nil {
			p.owned.CloseIdleConnections()
		}

		if err := os.RemoveAll(p.dir); err != nil {
			p.closeErr = fmt.Errorf("failed to remove the proxy certificate: %w", err)
		}
	})

	return p.closeErr
}

// serve answers one request, going through the checks in order.
func (p *Proxy) serve(w http.ResponseWriter, r *http.Request) {
	// A request with the wrong secret is not the plugin, so it is not counted as
	// something the plugin was denied.
	if rej := checkBearer(r, p.secret); rej != nil {
		rej.write(w)

		return
	}

	rej := checkRequestLine(r, p.addr)

	var t target
	if rej == nil {
		t, rej = parseTarget(r.RequestURI)
	}

	if rej == nil {
		rej = checkScope(p.policy, p.scopes, p.pluginID, r.Method, t)
	}

	if rej != nil {
		path, _, _ := strings.Cut(r.RequestURI, "?")

		switch {
		case rej.unmatched:
			p.denials.denyUnmatched(r.Method, path)
		case rej.code == codeInsufficientScope:
			p.denials.deny(rej.scope, r.Method, path)
		default:
			// A rejection for any other reason is not a scope problem, so the summary
			// does not tell the user to change the scopes for it.
			p.denials.rejectRequest(r.Method, path, rej.code)
		}

		rej.write(w)

		return
	}

	p.forward(w, r, t)
}

// checkBearer checks that the request carries the secret of the run as its
// bearer token. The secret is only read from the header, never from the query.
func checkBearer(r *http.Request, secret string) *rejection {
	var presented string

	ok := false
	if values := r.Header.Values("Authorization"); len(values) == 1 {
		presented, ok = strings.CutPrefix(values[0], "Bearer ")
	}

	if ok && subtle.ConstantTimeCompare([]byte(presented), []byte(secret)) == 1 {
		return nil
	}

	rej := reject(http.StatusUnauthorized, codeInvalidProxyToken, "The proxy token is missing or wrong.")
	rej.header = http.Header{}
	rej.header.Set("WWW-Authenticate", "Bearer")

	return rej
}

// checkRequestLine checks the parts of a request that are about where it goes
// and how: it must be an ordinary request to the listener, with one of the
// methods the proxy forwards.
func checkRequestLine(r *http.Request, addr string) *rejection {
	switch {
	case r.Method == http.MethodConnect:
		return reject(http.StatusBadRequest, codeBadRequest, "The proxy does not tunnel connections.")
	case !strings.HasPrefix(r.RequestURI, "/"):
		return reject(http.StatusBadRequest, codeBadRequest,
			"The request target "+quoted(r.RequestURI)+" must be a path, not a URL.")
	case r.Host != addr:
		return reject(http.StatusBadRequest, codeBadRequest,
			"The Host header "+quoted(r.Host)+" must be the address of the proxy, "+addr+".")
	case !slices.Contains(allowedMethods, r.Method):
		rej := reject(http.StatusMethodNotAllowed, codeMethodNotAllowed,
			"The method "+quoted(r.Method)+" is not allowed. Use "+strings.Join(allowedMethods, ", ")+".")
		rej.header = http.Header{}
		rej.header.Set("Allow", strings.Join(allowedMethods, ", "))

		return rej
	}

	return nil
}

// checkScope checks that the call is in the scope table, that no other rule
// could be meant by it, and that the command declared a scope that allows it.
func checkScope(policy *Policy, declared map[string]struct{}, pluginID, method string, t target) *rejection {
	matched, ok := policy.match(method, t.segments)
	if !ok {
		rej := reject(http.StatusForbidden, codeNoScopeRule, fmt.Sprintf(
			"Plugin %s cannot call %s %s because this call is not in the registry's scope table.",
			safeText(pluginID), method, safeText(t.path)))
		rej.unmatched = true

		return rej
	}

	if policy.ambiguous(method, t.segments, matched) {
		return reject(http.StatusBadRequest, codeBadRequest, fmt.Sprintf(
			"Plugin %s cannot call %s %s because the path is ambiguous: it also matches another endpoint when letter case is ignored.",
			safeText(pluginID), method, safeText(t.path)))
	}

	if matched.allowedBy(declared) {
		return nil
	}

	needed := safeText(matched.anyOf[0])

	var others string

	if len(matched.anyOf) > 1 {
		alternatives := make([]string, 0, len(matched.anyOf)-1)
		for _, scope := range matched.anyOf[1:] {
			alternatives = append(alternatives, safeText(scope))
		}

		others = " (or: " + strings.Join(alternatives, ", ") + ")"
	}

	rej := reject(http.StatusForbidden, codeInsufficientScope, fmt.Sprintf(
		"Plugin %s did not declare scope %q%s required for %s %s. Add it to permissions.scopes in plugin.json.",
		safeText(pluginID), needed, others, method, safeText(t.path)))
	rej.scope = needed

	return rej
}

// outgoing is a request to the tenant, ready to be sent more than once.
type outgoing struct {
	method string
	target target
	header http.Header
	body   []byte
}

// upstreamResponse is a response of the tenant, read in full.
type upstreamResponse struct {
	status int
	header http.Header
	body   []byte
}

// forward sends the checked request to the tenant and answers the plugin with
// the response, after the secrets were removed from it.
func (p *Proxy) forward(w http.ResponseWriter, r *http.Request, t target) {
	// A slot is taken before the body is read, so that the calls that wait do not
	// hold a buffered body. A call whose client went away stops waiting.
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-r.Context().Done():
		return
	}

	// The read deadline of the server started when the headers arrived, and the
	// wait for a slot may have used it up, so a body gets a deadline of its own. A
	// request without a body gets none: the server already reads the connection in
	// the background, to notice that the client went away, and a deadline set now
	// would cancel the call when it passes. A body that is read to its end is no
	// risk, because the server clears the deadline when it starts that background
	// read. A connection that cannot change its deadline keeps the one it has.
	if r.Body != nil && r.Body != http.NoBody {
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(p.readTimeout))
	}

	body, rej := readRequestBody(w, r)
	if rej != nil {
		rej.write(w)

		return
	}

	request := outgoing{method: r.Method, target: t, header: make(http.Header), body: body}

	for _, name := range requestHeaders {
		if values := r.Header.Values(name); len(values) > 0 {
			request.header[name] = values
		}
	}

	request.header.Set("User-Agent", withProduct(r.Header.Values("User-Agent"), p.userAgent))

	response, rej := p.call(r.Context(), request)
	if rej != nil {
		rej.write(w)

		return
	}

	// Only a 403 is a refusal. Any other 4xx answer, such as a 404 for a resource
	// that does not exist, is a normal answer that the plugin handles. The call
	// above never returns a 401, because it turns one into an answer of its own.
	if response.status == http.StatusForbidden {
		path, _, _ := strings.Cut(r.RequestURI, "?")
		code, message := upstreamError(response)
		p.denials.refuse(r.Method, path, response.status, code, message)
	}

	cleaned, removed, rej := p.inspect(response)
	if rej != nil {
		rej.write(w)

		return
	}

	writeResponse(w, response, cleaned, removed)
}

// readRequestBody reads the body of the request, up to the limit.
func readRequestBody(w http.ResponseWriter, r *http.Request) ([]byte, *rejection) {
	if r.ContentLength > maxRequestBody {
		return nil, requestTooLarge()
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	if err != nil {
		var limit *http.MaxBytesError
		if errors.As(err, &limit) {
			return nil, requestTooLarge()
		}

		return nil, reject(http.StatusBadRequest, codeBadRequest, "The request body could not be read.")
	}

	return body, nil
}

// requestTooLarge is what the plugin gets when its request body is over the limit.
func requestTooLarge() *rejection {
	return reject(http.StatusRequestEntityTooLarge, codePayloadTooLarge, "The request body is too large.")
}

// sessionExpired is what the plugin gets when the session was rejected and could
// not be renewed.
func sessionExpired() *rejection {
	return reject(http.StatusUnauthorized, codeSessionExpired,
		"Your Auth0 session has expired or was rejected. Run `auth0 login` and try again.")
}

// renewalFailed is what the plugin gets when the token was rejected and the
// renewal failed, in a run that has a time limit, for a reason other than the
// session needing the user.
func renewalFailed() *rejection {
	return reject(http.StatusBadGateway, codeUpstreamFailed,
		"Your Auth0 session could not be renewed. Try again, and run `auth0 login` if it keeps failing.")
}

// renewalMayPass reports whether a failed renewal in a long run is worth trying
// again: it is not one that needs the user, and fewer than maxFailedRenewals in
// a row have failed.
func (p *Proxy) renewalMayPass(err error) bool {
	if errors.Is(err, ErrReloginRequired) {
		return false
	}

	p.refreshMu.Lock()
	defer p.refreshMu.Unlock()

	return !p.reloginNeeded && p.failedRenewals < maxFailedRenewals
}

// renewalPending is what the plugin gets in a long run when the token was
// rejected and could not be renewed right now: it was renewed too recently, or
// the renewal failed in a way that may pass. The session may be fine, so the
// answer is one that a plugin retries, with the wait in Retry-After rounded up to
// whole seconds.
func renewalPending(wait time.Duration) *rejection {
	seconds := max(int((wait+time.Second-1)/time.Second), 1)

	rej := reject(http.StatusServiceUnavailable, codeUpstreamFailed,
		fmt.Sprintf("Your Auth0 session could not be renewed right now. Try again in %d seconds.", seconds))
	rej.header = http.Header{"Retry-After": []string{strconv.Itoa(seconds)}}

	return rej
}

// call sends the request with the token of the session. When the tenant answers
// 401 it asks for a new token once and sends the request again once. A second 401
// is not tried again.
func (p *Proxy) call(ctx context.Context, request outgoing) (upstreamResponse, *rejection) {
	token, err := p.token(ctx)
	if err != nil || token == "" {
		return upstreamResponse{}, sessionExpired()
	}

	response, rej := p.send(ctx, request, token)
	if rej != nil || response.status != http.StatusUnauthorized {
		return response, rej
	}

	renewed, err := p.refresh(ctx, token)

	var throttled *refreshThrottledError

	switch {
	case errors.As(err, &throttled):
		return upstreamResponse{}, renewalPending(throttled.wait)
	case err != nil && p.longRun && p.renewalMayPass(err):
		// A run with no time limit may be days long, so a renewal that failed for
		// a reason other than needing the user, such as a network error, is worth
		// trying again once the interval has passed.
		return upstreamResponse{}, renewalPending(longRunRefreshInterval)
	case err != nil && !p.longRun && !errors.Is(err, ErrReloginRequired) && !errors.Is(err, errRefreshLimit):
		// The renewal failed for a reason that logging in again does not fix, such
		// as a network error, so the session is not declared expired. The attempt
		// still counts against the refreshes of the run, which is what keeps a
		// tenant that fails every time from being hammered.
		return upstreamResponse{}, renewalFailed()
	}

	if err != nil || renewed == "" || renewed == token {
		return upstreamResponse{}, sessionExpired()
	}

	response, rej = p.send(ctx, request, renewed)
	if rej == nil && response.status == http.StatusUnauthorized {
		return upstreamResponse{}, sessionExpired()
	}

	return response, rej
}

// refreshCall is one call to the Refresh method of the token source.
type refreshCall struct {
	// The done channel is closed when the call returned. The token and the error
	// are only read after that.
	done  chan struct{}
	token string
	err   error
}

// refresh gets a new token after failed was rejected. Calls that were rejected
// with the same token share one call to the source: the first one starts it and
// the others wait for the same answer, or find the token already replaced. The
// source is asked at most maxRefreshes times in a run, so that a tenant that
// keeps answering 401 cannot make the proxy hammer it. In a long run there is no
// cap on the count, and the source is asked at most once in
// longRunRefreshInterval instead. Every call stops waiting after the upstream
// timeout.
func (p *Proxy) refresh(ctx context.Context, failed string) (string, error) {
	call, current, err := p.startRefresh(ctx, failed)
	if call == nil {
		return current, err
	}

	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	select {
	case <-call.done:
		return call.token, call.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// startRefresh returns the refresh in flight, and starts one when there is none
// and the token still is the one that failed. It returns no call, and the token
// or the error to use, when there is nothing to wait for. The call to the source
// runs on its own goroutine with a context of its own, so that the call that
// started it giving up does not cancel it for the others. What it returns after
// every caller gave up is dropped, and then a new refresh may start.
func (p *Proxy) startRefresh(ctx context.Context, failed string) (*refreshCall, string, error) {
	p.refreshMu.Lock()
	defer p.refreshMu.Unlock()

	current, err := p.token(ctx)
	if err != nil {
		return nil, "", err
	}

	if current != failed {
		return nil, current, nil
	}

	if p.reloginNeeded {
		return nil, "", ErrReloginRequired
	}

	if p.inflight != nil {
		return p.inflight, "", nil
	}

	if p.longRun {
		started := p.now()
		if elapsed := started.Sub(p.lastRefresh); !p.lastRefresh.IsZero() && elapsed < longRunRefreshInterval {
			return nil, "", &refreshThrottledError{wait: longRunRefreshInterval - elapsed}
		}

		p.lastRefresh = started
	} else if p.refreshes >= maxRefreshes {
		return nil, "", errRefreshLimit
	}

	p.refreshes++

	call := &refreshCall{done: make(chan struct{})}
	p.inflight = call

	refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), p.timeout)

	go func() {
		defer cancel()

		token, err := p.tokens.Refresh(refreshCtx)

		p.refreshMu.Lock()
		defer p.refreshMu.Unlock()

		call.token, call.err = token, err

		switch {
		case err == nil:
			p.failedRenewals = 0
		case errors.Is(err, ErrReloginRequired):
			p.reloginNeeded = true
		default:
			p.failedRenewals++
		}
		p.inflight = nil

		close(call.done)
	}()

	return call, "", nil
}

// token returns the current token of the token source, which gives it the
// upstream timeout as its deadline. Token must not block, so the source is called
// directly, and only Refresh, which may take long, runs on a goroutine of its own
// that the proxy stops waiting for, see startRefresh.
func (p *Proxy) token(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	return p.tokens.Token(ctx)
}

// send makes one request to the tenant and reads the whole response. It does not
// follow redirects: the token only goes where the proxy chose to send it.
func (p *Proxy) send(ctx context.Context, request outgoing, token string) (upstreamResponse, *rejection) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	var body io.Reader
	if len(request.body) > 0 {
		body = bytes.NewReader(request.body)
	}

	upstream, err := http.NewRequestWithContext(ctx, request.method, "https://"+p.domain, body)
	if err != nil {
		return upstreamResponse{}, reject(http.StatusBadGateway, codeUpstreamFailed, "The request to Auth0 could not be made.")
	}

	// Forward the decoded path that the scope check saw. The URL type escapes it
	// the one way, so nothing is interpreted a second time.
	upstream.URL.Path = request.target.path
	upstream.URL.RawQuery = request.target.query
	upstream.Header = request.header.Clone()
	upstream.Header.Set("Authorization", "Bearer "+token)

	resp, err := p.transport.RoundTrip(upstream)
	if err != nil {
		return upstreamResponse{}, reject(http.StatusBadGateway, codeUpstreamFailed, "Auth0 could not be reached.")
	}

	defer resp.Body.Close()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 && resp.StatusCode != http.StatusNotModified {
		return upstreamResponse{}, reject(http.StatusBadGateway, codeUpstreamRedirect, "Auth0 answered with a redirect, which the proxy does not follow.")
	}

	content, err := plugins.ReadCapped(resp.Body, maxResponseBody)
	if errors.Is(err, plugins.ErrTooLarge) {
		return upstreamResponse{}, reject(http.StatusBadGateway, codeUnsupportedResponse, "The response of Auth0 is too large for the proxy to check.")
	}

	if err != nil {
		return upstreamResponse{}, reject(http.StatusBadGateway, codeUpstreamFailed, "The response of Auth0 could not be read.")
	}

	return upstreamResponse{status: resp.StatusCode, header: resp.Header, body: content}, nil
}

// inspect returns the body of the response without its secret fields. A body
// that is not JSON cannot be checked, so it is not passed on.
// It also returns the names of the members that were removed.
func (p *Proxy) inspect(response upstreamResponse) ([]byte, []string, *rejection) {
	if len(response.body) == 0 {
		return nil, nil, nil
	}

	if encoding := response.header.Get("Content-Encoding"); encoding != "" && !strings.EqualFold(encoding, "identity") {
		return nil, nil, unsupportedResponse(response)
	}

	if !isJSON(response.header.Get("Content-Type")) {
		return nil, nil, unsupportedResponse(response)
	}

	cleaned, removed, err := stripSecrets(response.body, p.policy)
	if err != nil {
		return nil, nil, unsupportedResponse(response)
	}

	return cleaned, removed, nil
}

// passedHeaders are the headers of a response that cannot be checked that the
// plugin still gets, because a client acts on them whatever the body says. The
// name of a header is in its canonical form, and X-Ratelimit- is the start of
// every header of the rate limit.
var passedHeaders = []string{"Retry-After"}

const passedHeaderPrefix = "X-Ratelimit-"

// unsupportedResponse is what the plugin gets when a response cannot be checked
// for secrets. The body is never passed on. An answer that is an error keeps its
// status and the headers that tell a client when to try again, so that a plugin
// can back off from a 429 that came with a page and not with JSON. Any other
// status becomes a 502, because the plugin would take a success whose body is an
// error for the data it asked for.
func unsupportedResponse(response upstreamResponse) *rejection {
	rej := reject(http.StatusBadGateway, codeUnsupportedResponse,
		"The response of Auth0 is not JSON that the proxy can check, so it was not passed on.")

	if response.status < 400 || response.status > 599 {
		return rej
	}

	rej.status = response.status
	rej.header = http.Header{}

	for name, values := range response.header {
		if slices.Contains(passedHeaders, name) || strings.HasPrefix(name, passedHeaderPrefix) {
			rej.header[name] = slices.Clone(values)
		}
	}

	return rej
}

// withProduct returns the user agent that the plugin sent with the product token
// of the proxy after it, so that the plugin stays first.
func withProduct(agents []string, product string) string {
	if agent := strings.TrimSpace(strings.Join(agents, " ")); agent != "" {
		return agent + " " + product
	}

	return product
}

// productVersion turns the ID of a plugin into the version part of a product
// token, which has no slash: the slash becomes a dot, and any other character
// that a token may not have becomes an underscore.
func productVersion(pluginID string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			return r
		case r == '/':
			return '.'
		default:
			return '_'
		}
	}, pluginID)
}

// isJSON reports whether a Content-Type header names JSON.
func isJSON(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)

	return err == nil && (mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"))
}

// writeResponse answers the plugin with the status and the headers of the
// response and the cleaned body. When members were removed, it names them in the
// stripped header. A stripped header of the tenant is never passed on, so that a
// response cannot make the plugin believe what the proxy did not do.
func writeResponse(w http.ResponseWriter, response upstreamResponse, body []byte, removed []string) {
	// The headers that the Connection header names are hop by hop too.
	var named []string

	for _, value := range response.header.Values("Connection") {
		for name := range strings.SplitSeq(value, ",") {
			named = append(named, http.CanonicalHeaderKey(strings.TrimSpace(name)))
		}
	}

	for name, values := range response.header {
		if !slices.Contains(droppedResponseHeaders, name) && !slices.Contains(named, name) && !strings.EqualFold(name, strippedHeader) {
			w.Header()[name] = values
		}
	}

	if value := strippedValue(removed); value != "" {
		w.Header().Set(strippedHeader, value)
	}

	if response.status != http.StatusNoContent && response.status != http.StatusNotModified {
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	}

	w.WriteHeader(response.status)
	_, _ = w.Write(body)
}

// checkDomain checks that the tenant domain is a bare host name with a dot in
// it, and returns it in lowercase. A scheme, port, path, user info or an IP
// address are not host names, so none of them is accepted.
func checkDomain(domain string) (string, error) {
	lower := strings.ToLower(domain)
	labels := strings.Split(lower, ".")

	valid := len(lower) <= 253 && len(labels) >= 2
	for _, label := range labels {
		valid = valid && len(label) >= 1 && len(label) <= 63 &&
			!strings.HasPrefix(label, "-") && !strings.HasSuffix(label, "-") &&
			strings.Trim(label, "abcdefghijklmnopqrstuvwxyz0123456789-") == ""
	}

	// A top level domain is never all digits, which also rules out IP addresses.
	valid = valid && strings.Trim(labels[len(labels)-1], "0123456789") != ""

	if !valid {
		return "", fmt.Errorf("%w (got %q)", ErrInvalidDomain, domain)
	}

	return lower, nil
}

// newSecret returns the secret the plugin calls the proxy with.
func newSecret() (string, error) {
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("failed to generate the proxy secret: %w", err)
	}

	return hex.EncodeToString(random), nil
}

// newTransport returns the transport that reaches the tenant: a copy of the
// default transport that speaks HTTP/1.1 only. Once the default transport has
// been used, its TLS config lists h2 in the protocols it offers, and the clone
// carries that over. The server would then pick h2, which the clone cannot
// speak, so the offer is narrowed to HTTP/1.1.
func newTransport() *http.Transport {
	transport := &http.Transport{Proxy: http.ProxyFromEnvironment, TLSHandshakeTimeout: 10 * time.Second}
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = base.Clone()
	}

	transport.ForceAttemptHTTP2 = false
	transport.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}

	if transport.TLSClientConfig != nil {
		transport.TLSClientConfig.NextProtos = []string{"http/1.1"}
	}

	return transport
}
