package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// grantedScopesVariable is the variable that tells a plugin which of the scopes
// it declared the session of the run has.
const grantedScopesVariable = "AUTH0_PLUGIN_GRANTED_SCOPES"

// scopeNamePattern is the shape of the name of a scope in a manifest.
var scopeNamePattern = regexp.MustCompile(`^[a-z][a-z_]*:[a-z0-9_]+$`)

// tokenScopes returns the sorted scope names in the scope claim of an access
// token, and false when the scopes are not known: the token does not have three
// parts, its payload is not base64url encoded JSON, or it has no scope claim that
// is a string with at least one valid name. A name that is not shaped like the
// name of a scope in a manifest is dropped on its own, and so is a name that is
// repeated.
//
// The signature is not checked, and that is safe because the result is advice for
// the plugin and nothing is decided with it. The proxy still allows a call only
// when the scopes that the command declared allow it, and the Management API
// still checks the token itself, so a token that was made up or altered can at
// worst make the plugin skip a call it could have made, or make a call that the
// API then refuses. The scopes are those of the token when the run starts, and a
// token that the CLI renews during the run may have others. No error is returned, and nothing from the payload is kept
// except the names of scopes, so a claim that is not a scope never leaves this
// function.
func tokenScopes(token string) ([]string, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, false
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, false
	}

	// The claims are read by their exact names, because the decoder of a struct
	// would also take a claim named Scope or SCOPE.
	var claims map[string]json.RawMessage

	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, false
	}

	var scope string

	if err := json.Unmarshal(claims["scope"], &scope); err != nil {
		return nil, false
	}

	var names []string

	for _, name := range strings.Fields(scope) {
		if scopeNamePattern.MatchString(name) {
			names = append(names, name)
		}
	}

	if len(names) == 0 {
		return nil, false
	}

	slices.Sort(names)

	return slices.Compact(names), true
}

// tokenSource gives the access token of the session of a run.
type tokenSource interface {
	Token(ctx context.Context) (string, error)
}

// grantedScopes returns the scopes of the session that the command declared, and
// whether the scopes of the session are known. A plugin learns which of its own
// scopes it has, and nothing about the other scopes of the session. The result
// is empty, and not nil, when the scopes are known and the command has none of
// them.
func grantedScopes(ctx context.Context, tokens tokenSource, declared []string) ([]string, bool) {
	token, err := tokens.Token(ctx)
	if err != nil {
		return nil, false
	}

	held, known := tokenScopes(token)
	if !known {
		return nil, false
	}

	granted := []string{}

	for _, name := range declared {
		if slices.Contains(held, name) {
			granted = append(granted, name)
		}
	}

	return granted, true
}
