package cli

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/auth"
	"github.com/auth0/auth0-cli/internal/config"
	"github.com/auth0/auth0-cli/internal/display"
	"github.com/auth0/auth0-cli/internal/plugins"
	"github.com/auth0/auth0-cli/internal/plugins/proxy"
	"github.com/auth0/auth0-cli/internal/plugins/registry"
	"github.com/auth0/auth0-cli/internal/plugins/registry/registrytest"
)

// The conformance test is the safety net for every plugin that is written
// against the contract of the framework. A fixture plugin, which is a copy of the
// test binary, runs through the real path of the CLI: the command tree that
// registerPluginCommands builds, the real runner and the real loopback proxy. Only
// the Management API is a stub, with the answers that each case needs. A case that
// passes by calling a helper of the production code would prove nothing about a
// plugin, so every case below starts the plugin and looks at what it saw or at
// what the CLI did with its result.

// fixtureModes are the modes of the fixture plugin that the conformance test
// adds. The mode comes from --mode= and the options from the other --name=value
// arguments. A mode returns the exit code of the plugin.
var fixtureModes = map[string]func(options map[string]string) int{
	"call-report": fixtureCallReport,
}

// conformanceCall is what the fixture plugin prints in its call-report mode: the
// answer that it got from the proxy to its call.
type conformanceCall struct {
	Status int         `json:"status"`
	Header http.Header `json:"header"`
	Body   string      `json:"body"`
}

// fixtureCallReport makes a call to the Management API through the proxy, as a
// plugin does, and prints the status, the headers and the body of the answer as
// one line of JSON. It ends with the code of --code= when there is one, so that a
// plugin that was denied a call can fail with a code of its own.
func fixtureCallReport(options map[string]string) int {
	certificate, err := os.ReadFile(os.Getenv("AUTH0_PLUGIN_CA_CERT"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)

		return 2
	}

	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(certificate)

	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}}

	request, err := http.NewRequest(http.MethodGet, "https://"+os.Getenv("AUTH0_PLUGIN_DOMAIN")+options["--path"], nil)
	if err != nil {
		return 2
	}

	request.Header.Set("Authorization", "Bearer "+os.Getenv("AUTH0_PLUGIN_MANAGEMENT_TOKEN"))

	response, err := client.Do(request)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)

		return 2
	}

	defer response.Body.Close()

	body, _ := io.ReadAll(response.Body)

	data, err := json.Marshal(conformanceCall{Status: response.StatusCode, Header: response.Header, Body: string(body)})
	if err != nil {
		return 2
	}

	fmt.Fprintln(os.Stdout, string(data))

	if code, err := strconv.Atoi(options["--code"]); err == nil {
		return code
	}

	return 0
}

// conformanceAnswer is what the stub of the Management API answers for a path.
type conformanceAnswer struct {
	status int
	header http.Header
	body   string
}

// conformanceRequest is a call that reached the stub of the Management API.
type conformanceRequest struct {
	path   string
	header http.Header
}

// conformanceTenant stands in for the Management API. It answers a path with
// the answer that was set for it, and with an empty JSON object otherwise, and
// remembers every call that it got, with the headers that the proxy sent.
type conformanceTenant struct {
	mu       sync.Mutex
	answers  map[string]conformanceAnswer
	requests []conformanceRequest
}

func (c *conformanceTenant) RoundTrip(request *http.Request) (*http.Response, error) {
	c.mu.Lock()
	c.requests = append(c.requests, conformanceRequest{path: request.URL.Path, header: request.Header.Clone()})
	answer, found := c.answers[request.URL.Path]
	c.mu.Unlock()

	if !found {
		answer = conformanceAnswer{status: http.StatusOK, body: `{}`}
	}

	header := answer.header.Clone()
	if header == nil {
		header = http.Header{}
	}

	if header.Get("Content-Type") == "" {
		header.Set("Content-Type", "application/json")
	}

	return &http.Response{
		StatusCode:    answer.status,
		Header:        header,
		Body:          io.NopCloser(strings.NewReader(answer.body)),
		ContentLength: int64(len(answer.body)),
		Request:       request,
	}, nil
}

// paths returns the paths of the calls that reached the tenant, in order.
func (c *conformanceTenant) paths() []string {
	c.mu.Lock()
	defer c.mu.Unlock()

	paths := make([]string, 0, len(c.requests))
	for _, request := range c.requests {
		paths = append(paths, request.path)
	}

	return paths
}

// sent returns the calls that reached the tenant.
func (c *conformanceTenant) sent() []conformanceRequest {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.requests)
}

// conformanceScopeTable is the signed scope table of the conformance test. The
// scope read:connections_options is a field scope: it allows the one route that
// lists it and no other.
func conformanceScopeTable() registry.ScopeTable {
	return registry.ScopeTable{FormatVersion: 1, Rules: []registry.ScopeRule{
		{Method: "GET", Path: "/api/v2/clients", AnyOf: []string{"read:clients"}},
		{Method: "GET", Path: "/api/v2/users", AnyOf: []string{"read:users"}},
		{Method: "GET", Path: "/api/v2/hooks", AnyOf: []string{"read:hooks"}},
		{Method: "GET", Path: "/api/v2/connections", AnyOf: []string{"read:connections"}},
		{Method: "GET", Path: "/api/v2/connections/{id}", AnyOf: []string{"read:connections"}, FieldScopes: []string{"read:connections_options"}},
	}}
}

// conformanceOutput is the output that the commands of the conformance plugin
// declare, so that a case can ask for any of the output flags.
func conformanceOutput() *plugins.Output {
	return &plugins.Output{JSON: true, CSV: true, AgentMode: true}
}

// conformanceCommands returns a plugin whose root command reads clients and
// documents its exit codes, and that has a command that reads users.
func conformanceCommands() []plugins.Command {
	return []plugins.Command{
		{
			Name:        pluginTestBin,
			Description: "Check a tenant",
			Output:      conformanceOutput(),
			Permissions: fixturePermissions([]string{"read:clients"}),
			ExitCodes: []plugins.ExitCode{
				{Code: 255, Meaning: "The plugin crashed."},
				{Code: 1, Meaning: "The check failed."},
				{Code: 3, Meaning: "The check found a problem."},
			},
		},
		{
			Name:        "scan",
			Description: "Scan the users",
			Output:      conformanceOutput(),
			Permissions: fixturePermissions([]string{"read:users"}),
		},
	}
}

// newConformanceEnv returns an environment with the plugin installed and
// approved, a stub tenant that gives the answers, and the signed index with the
// scope table of the conformance test. The changes are applied to the index
// before it is published.
func newConformanceEnv(t *testing.T, commands []plugins.Command, answers map[string]conformanceAnswer, change ...func(*registrytest.IndexBuilder)) (*runEnv, *conformanceTenant) {
	t.Helper()

	table := func(builder *registrytest.IndexBuilder) { builder.SetScopeTable(conformanceScopeTable()) }

	r := newRunEnv(t, commands, append([]func(*registrytest.IndexBuilder){table}, change...)...)
	tenant := &conformanceTenant{answers: answers}

	r.svc.transport = tenant
	r.approve()

	return r, tenant
}

// observed returns what the fixture plugin printed in its call-report mode.
func (r *runEnv) observed(t *testing.T) conformanceCall {
	t.Helper()

	var call conformanceCall

	require.NoError(t, json.Unmarshal(r.stdout.Bytes(), &call), r.stdout.String())

	return call
}

// callAs runs the command of the plugin with the words, makes the fixture plugin
// call the path, and returns the error of the run.
func (r *runEnv) callAs(path string, words ...string) error {
	return r.exec(append(slices.Clone(words), "--mode=call-report", "--path="+path)...)
}

// conformanceDetails is what the error envelope of a failed plugin run has under
// details.
type conformanceDetails struct {
	PluginID    string             `json:"pluginId"`
	Version     string             `json:"version"`
	ExitCode    int                `json:"exitCode"`
	DeniedCalls []proxy.DeniedCall `json:"deniedCalls"`
}

// detailsOf returns the details of the error envelope that the CLI builds for an
// error.
func detailsOf(t *testing.T, err error) conformanceDetails {
	t.Helper()

	var details conformanceDetails

	require.NoError(t, json.Unmarshal(buildErrorEnvelope(err).Error.Details, &details))

	return details
}

// completeWords returns the candidates that shell completion offers for the
// words, and checks that completing starts no plugin and opens no session.
func (r *runEnv) completeWords(t *testing.T, words ...string) []string {
	t.Helper()

	require.NoError(t, r.exec(append([]string{"__complete"}, words...)...))

	var offered []string

	for line := range strings.SplitSeq(r.stdout.String(), "\n") {
		// The last line is the directive, and a candidate may have a tab and a
		// description.
		if line == "" || line[0] == ':' {
			continue
		}

		name, _, _ := strings.Cut(line, "	")
		offered = append(offered, name)
	}

	assert.False(t, r.started(), "completion must not start the plugin")
	assert.Zero(t, r.logins, "completion must not open a session")

	return offered
}

// commandNodes returns the nodes that auth0 commands prints for a plugin, as a
// flat list in the JSON form that an agent reads.
func (r *runEnv) commandNodes(t *testing.T, flat bool) []commandNode {
	t.Helper()

	args := []string{"commands", pluginTestBin, "--detailed", "--json"}
	if flat {
		args = append(args, "--flat")
	}

	var err error

	out := captureOutput(t, func() { err = r.exec(args...) })
	require.NoError(t, err)

	var nodes []commandNode

	require.NoError(t, json.Unmarshal([]byte(out), &nodes), out)

	return nodes
}

// nodeAt returns the node with the path from a list of nodes or from the nodes
// below them.
func nodeAt(nodes []commandNode, path string) (commandNode, bool) {
	for _, node := range nodes {
		if node.Path == path {
			return node, true
		}

		if found, ok := nodeAt(node.Subcommands, path); ok {
			return found, true
		}
	}

	return commandNode{}, false
}

func TestConformance(t *testing.T) {
	t.Run("Plugin exits 1, 3, 255: CLI exits the same, agent envelope carries exitCode", func(t *testing.T) {
		for _, code := range []int{1, 3, 255} {
			t.Run(strconv.Itoa(code), func(t *testing.T) {
				r, _ := newConformanceEnv(t, conformanceCommands(), nil)

				var reported []error

				defer func(previous func(error) bool) { reportException = previous }(reportException)
				reportException = func(err error) bool {
					reported = append(reported, err)

					return true
				}

				err := r.exec(pluginTestBin, "--agent-mode", "--mode=exit", "--code="+strconv.Itoa(code))

				require.Error(t, err)
				assert.Equal(t, "plugin_exit", errorReason(err))
				assert.Equal(t, code, exitCodeForError(err), "the process exits with the code of the plugin")

				// The path of Execute: the envelope goes to stderr and the exit code is
				// the one of the plugin.
				r.cli.agentMode = true
				r.stderr.Reset()

				assert.Equal(t, code, finishWithError(r.cli, err))
				assert.Empty(t, reported, "the exit of a plugin is not a crash")

				var envelope struct {
					Error struct {
						Code    string          `json:"code"`
						Reason  string          `json:"reason"`
						Details json.RawMessage `json:"details"`
					} `json:"error"`
				}

				require.NoError(t, json.Unmarshal(r.stderr.Bytes(), &envelope), r.stderr.String())
				assert.Equal(t, "plugin", envelope.Error.Code)
				assert.Equal(t, "plugin_exit", envelope.Error.Reason)

				var details conformanceDetails

				require.NoError(t, json.Unmarshal(envelope.Error.Details, &details))
				assert.Equal(t, code, details.ExitCode)
				assert.Equal(t, pluginTestID, details.PluginID)
			})
		}
	})

	t.Run("Declared exit codes show in help, sorted, and in commands --json --detailed, and a command without them shows none", func(t *testing.T) {
		r, _ := newConformanceEnv(t, conformanceCommands(), nil)

		require.NoError(t, r.exec(pluginTestBin, "--help"))

		help := r.stdout.String()

		assert.Contains(t, help, "Exit codes:\n  1    The check failed.\n  3    The check found a problem.\n  255  The plugin crashed.", help)
		assert.False(t, r.started())

		require.NoError(t, r.exec(pluginTestBin, "scan", "--help"))
		assert.NotContains(t, r.stdout.String(), "Exit codes", "scan declares no exit codes")

		nodes := r.commandNodes(t, true)

		root, found := nodeAt(nodes, "auth0 "+pluginTestBin)
		require.True(t, found)
		assert.Equal(t, []commandExitCode{
			{Code: 1, Meaning: "The check failed."},
			{Code: 3, Meaning: "The check found a problem."},
			{Code: 255, Meaning: "The plugin crashed."},
		}, root.ExitCodes)

		scan, found := nodeAt(nodes, "auth0 "+pluginTestBin+" scan")
		require.True(t, found)
		assert.Empty(t, scan.ExitCodes)
	})

	t.Run("Declared flag default and enum show in help, completion and agent schema; dev validate rejects a bad default or enum", func(t *testing.T) {
		commands := []plugins.Command{
			{
				Name:        pluginTestBin,
				Description: "Check a tenant",
				Permissions: fixturePermissions([]string{"read:clients"}),
			},
			{
				Name:        "scan",
				Description: "Scan the users",
				Flags: []plugins.Flag{
					{Name: "format", Shorthand: "f", Type: plugins.FlagTypeString, Description: "Output format", Default: "table", Enum: []string{"table", "json"}},
					{Name: "level", Type: plugins.FlagTypeString, Description: "The level", Required: true, Enum: []string{"low", "high"}},
					{Name: "depth", Type: plugins.FlagTypeInt, Description: "How deep", Default: "3"},
				},
				Permissions: fixturePermissions([]string{"read:users"}),
			},
		}

		r := newRunEnv(t, commands)

		t.Run("help", func(t *testing.T) {
			require.NoError(t, r.exec(pluginTestBin, "scan", "--help"))

			help := r.stdout.String()

			assert.Equal(t, `-f, --format string Output format (one of: table, json) (default "table")`, helpLineOf(help, "format"), help)
			assert.Equal(t, "--level string The level (required) (one of: low, high)", helpLineOf(help, "level"), help)
			assert.Equal(t, "--depth int How deep (default 3)", helpLineOf(help, "depth"), help)
			assert.False(t, r.started())
		})

		t.Run("completion", func(t *testing.T) {
			assert.Equal(t, []string{"table", "json"}, r.completeWords(t, pluginTestBin, "scan", "--format", ""))
			assert.Equal(t, []string{"json"}, r.completeWords(t, pluginTestBin, "scan", "--format", "j"))
			assert.Equal(t, []string{"low", "high"}, r.completeWords(t, pluginTestBin, "scan", "--level="))
		})

		t.Run("agent schema", func(t *testing.T) {
			scan, found := nodeAt(r.commandNodes(t, true), "auth0 checkmate scan")
			require.True(t, found)

			flags := map[string]commandFlag{}
			for _, flag := range scan.Flags {
				flags[flag.Name] = flag
			}

			require.Contains(t, flags, "format")
			assert.Equal(t, "table", flags["format"].Default)
			assert.Equal(t, []string{"table", "json"}, flags["format"].Enum)
			assert.False(t, flags["format"].Required)

			require.Contains(t, flags, "level")
			assert.Equal(t, []string{"low", "high"}, flags["level"].Enum)
			assert.True(t, flags["level"].Required)
			assert.Empty(t, flags["level"].Default)

			require.Contains(t, flags, "depth")
			assert.Equal(t, "3", flags["depth"].Default)
			assert.Empty(t, flags["depth"].Enum)
		})

		t.Run("dev validate accepts the manifest", func(t *testing.T) {
			e := newDevEnv(t)
			build := writeDevBuild(t, "1.0.0", commands, stubExecutable)

			require.NoError(t, e.run("plugin", "dev", "validate", build.Dir, "--json-compact"))
			assert.JSONEq(t, `{"valid":true,"problems":[],"warnings":[]}`, e.stdout.String())
		})

		rejected := []struct {
			name string
			flag plugins.Flag
			path string
		}{
			{"a default that is not in the enum", plugins.Flag{Name: "format", Type: plugins.FlagTypeString, Description: "Output format", Default: "xml", Enum: []string{"table", "json"}}, "default"},
			{"a default that is not a number", plugins.Flag{Name: "depth", Type: plugins.FlagTypeInt, Description: "How deep", Default: "deep"}, "default"},
			{"an enum with a value twice", plugins.Flag{Name: "format", Type: plugins.FlagTypeString, Description: "Output format", Enum: []string{"table", "table"}}, "enum"},
			{"an enum with an empty value", plugins.Flag{Name: "format", Type: plugins.FlagTypeString, Description: "Output format", Enum: []string{"table", ""}}, "enum"},
			{"an enum on a bool", plugins.Flag{Name: "verbose", Type: plugins.FlagTypeBool, Description: "Say more", Enum: []string{"true"}}, "enum"},
			{"a required flag with a default", plugins.Flag{Name: "format", Type: plugins.FlagTypeString, Description: "Output format", Required: true, Default: "table"}, "default"},
		}

		for _, test := range rejected {
			t.Run("dev validate rejects "+test.name, func(t *testing.T) {
				e := newDevEnv(t)

				bad := slices.Clone(commands)
				bad[1].Flags = []plugins.Flag{test.flag}

				build := writeDevBuild(t, "1.0.0", bad, stubExecutable)

				err := e.run("plugin", "dev", "validate", build.Dir, "--json")

				require.Error(t, err)
				assertValidationError(t, err, "plugin_manifest_invalid")

				var got display.PluginValidation

				require.NoError(t, json.Unmarshal(e.stdout.Bytes(), &got), e.stdout.String())
				assert.False(t, got.Valid)
				require.NotEmpty(t, got.Problems)

				paths := make([]string, 0, len(got.Problems))
				for _, problem := range got.Problems {
					paths = append(paths, problem.Path)
				}

				assert.True(t, slices.ContainsFunc(paths, func(path string) bool {
					return strings.Contains(path, "flags") && strings.Contains(path, test.path)
				}), "a problem names the flag field: %v", paths)
			})
		}
	})

	t.Run("A field scope allows only the route the table names", func(t *testing.T) {
		fieldOnly := []plugins.Command{{
			Name:        pluginTestBin,
			Description: "Check a tenant",
			Permissions: fixturePermissions([]string{"read:connections_options"}),
		}}

		r, tenant := newConformanceEnv(t, fieldOnly, nil)

		tests := []struct {
			name string
			path string
			want int
		}{
			{"the route that lists the field scope", "/api/v2/connections/con_1", http.StatusOK},
			{"the list route, which does not list it", "/api/v2/connections", http.StatusForbidden},
			{"an unrelated route", "/api/v2/clients", http.StatusForbidden},
			{"another unrelated route", "/api/v2/users", http.StatusForbidden},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				require.NoError(t, r.callAs(test.path, pluginTestBin))

				assert.Equal(t, test.want, r.observed(t).Status)
			})
		}

		assert.Equal(t, []string{"/api/v2/connections/con_1"}, tenant.paths(), "only the allowed call reached the tenant")

		t.Run("the normal scope of the route allows both routes that list it", func(t *testing.T) {
			normal := []plugins.Command{{
				Name:        pluginTestBin,
				Description: "Check a tenant",
				Permissions: fixturePermissions([]string{"read:connections"}),
			}}

			r, tenant := newConformanceEnv(t, normal, nil)

			for _, path := range []string{"/api/v2/connections/con_1", "/api/v2/connections"} {
				require.NoError(t, r.callAs(path, pluginTestBin))
				assert.Equal(t, http.StatusOK, r.observed(t).Status, path)
			}

			assert.Equal(t, []string{"/api/v2/connections/con_1", "/api/v2/connections"}, tenant.paths())
		})
	})

	t.Run("An optional scope that is not granted: no failure, no re-login", func(t *testing.T) {
		optional := plugins.ScopePermission{Name: "read:hooks", Reason: "Checks for Hooks.", Optional: true}

		t.Run("install", func(t *testing.T) {
			e := newPluginEnv(t)
			e.publish(e.index(e.release("1.0.0", withScopePermissions(optional))))
			e.loginAs(config.Tenant{Domain: pluginTestTenant, Scopes: slices.Clone(auth.RequiredScopes)})
			e.answer("y\n")

			logins := 0
			e.svc.login = func(context.Context, *cli) error {
				logins++

				return nil
			}

			require.NoError(t, e.run("plugin", "install", pluginTestBin, "--tenant", pluginTestTenant))

			out := e.stderr.String()

			assert.Equal(t, []string{pluginTestID}, e.installedIDs())
			assert.Zero(t, logins, "installing does not open a session")
			assert.Contains(t, out, "The plugin can use 1 optional scope that your login lacks, and it works without it:")
			assert.NotContains(t, out, "The plugin asks for", "the missing scope is not a gap")
			assert.NotContains(t, out, "Your login lacks", "the missing scope is not a gap")
			assert.NotContains(t, out, "denied")
		})

		t.Run("run", func(t *testing.T) {
			commands := []plugins.Command{{
				Name:        pluginTestBin,
				Description: "Check a tenant",
				Permissions: &plugins.Permissions{
					Scopes: []plugins.ScopePermission{{Name: "read:clients", Reason: "Reads applications."}, optional},
					Hosts:  []plugins.HostPermission{},
					Files:  []plugins.FilePermission{},
					Env:    []plugins.EnvPermission{},
				},
			}}

			// The session was granted read:clients and not read:hooks, so Auth0 refuses
			// the call that needs it.
			answers := map[string]conformanceAnswer{
				"/api/v2/hooks": {status: http.StatusForbidden, body: `{"statusCode":403,"error":"Forbidden","message":"Insufficient scope, expected any of: read:hooks","errorCode":"insufficient_scope"}`},
			}

			r, tenant := newConformanceEnv(t, commands, answers)
			saveTenant(t, config.Tenant{Domain: pluginTestTenant, Scopes: append(slices.Clone(auth.RequiredScopes), "read:clients")})

			require.NoError(t, r.callAs("/api/v2/hooks", pluginTestBin), "the plugin still runs and ends well")

			assert.Equal(t, http.StatusForbidden, r.observed(t).Status, "the call is allowed by the proxy and refused by Auth0")
			assert.Equal(t, 1, r.logins, "one session for the run and no second login")
			assert.NotContains(t, r.stderr.String(), "auth0 login", "no prompt to log in again")
			assert.Equal(t, []string{"/api/v2/hooks"}, tenant.paths())

			require.NoError(t, r.callAs("/api/v2/clients", pluginTestBin))
			assert.Equal(t, http.StatusOK, r.observed(t).Status)
			assert.Equal(t, 1, r.logins)
		})
	})

	t.Run("403 hooks_not_allowed, an unknown 403 code and insufficient_scope: the first two are generic with Auth0's words, the third gives scope advice", func(t *testing.T) {
		const (
			hooks        = `{"statusCode":403,"error":"Forbidden","message":"Hooks are not allowed for this tenant, please use Actions instead.","errorCode":"hooks_not_allowed"}`
			unknown      = `{"statusCode":403,"error":"Forbidden","message":"The flux capacitor is not enabled for this tenant.","errorCode":"flux_capacitor_disabled"}`
			insufficient = `{"statusCode":403,"error":"Forbidden","message":"Insufficient scope, expected any of: read:clients","errorCode":"insufficient_scope"}`
		)

		tests := []struct {
			name    string
			body    string
			code    string
			message string
			kind    string
		}{
			{"hooks_not_allowed", hooks, "hooks_not_allowed", "Hooks are not allowed for this tenant, please use Actions instead.", proxy.KindRefused},
			{"an invented code", unknown, "flux_capacitor_disabled", "The flux capacitor is not enabled for this tenant.", proxy.KindRefused},
			{"insufficient_scope", insufficient, "insufficient_scope", "Insufficient scope, expected any of: read:clients", proxy.KindScope},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				answers := map[string]conformanceAnswer{"/api/v2/clients": {status: http.StatusForbidden, body: test.body}}

				// A person: the plugin ends well, and the CLI says what happened.
				r, _ := newConformanceEnv(t, conformanceCommands(), answers)

				require.NoError(t, r.callAs("/api/v2/clients", pluginTestBin))

				seen := r.observed(t)

				assert.Equal(t, http.StatusForbidden, seen.Status)
				assert.Equal(t, test.body, seen.Body, "the plugin gets the answer of Auth0 unchanged")

				summary := r.stderr.String()

				if test.kind == proxy.KindRefused {
					assert.Contains(t, summary, "refused by Auth0, not a scope problem")
					assert.Contains(t, summary, "GET /api/v2/clients: 403 "+test.code+", "+strconv.Quote(test.message))
					assert.NotContains(t, summary, "Review permissions.scopes", "no advice about scopes")
					assert.NotContains(t, summary, "lacks a scope")
					assert.NotContains(t, summary, "denied")
				} else {
					assert.Contains(t, summary, "Auth0 refused 1 call because your session lacks a scope")
					assert.Contains(t, summary, "Review permissions.scopes in plugin.json.")
					assert.NotContains(t, summary, "not a scope problem")
				}

				// A machine: the plugin fails with a code of its own, and the envelope
				// has the call with the code and the words of Auth0.
				r, _ = newConformanceEnv(t, conformanceCommands(), answers)

				err := r.callAs("/api/v2/clients", pluginTestBin, "--agent-mode", "--code=3")

				require.Error(t, err)
				assert.Equal(t, "checkmate 1.0.0 exited with code 3", err.Error())
				assert.Empty(t, r.stderr.String(), "agent mode prints no summary")

				calls := detailsOf(t, err).DeniedCalls

				require.Len(t, calls, 1)
				assert.Equal(t, test.kind, calls[0].Kind)
				assert.Equal(t, http.StatusForbidden, calls[0].Status)
				assert.Equal(t, test.code, calls[0].ErrorCode)
				assert.Equal(t, test.message, calls[0].Message)
				assert.Equal(t, "/api/v2/clients", calls[0].Path)
			})
		}
	})

	t.Run("password under options.authentication_methods is kept, client_secret is removed, the stripped header lists it", func(t *testing.T) {
		const upstream = `{"name":"db","client_secret":"top-secret","options":{"bindPassword":"bind-secret","client_secret":"nested-secret","authentication_methods":{"password":{"enabled":true},"passkey":{"enabled":false}}}}`

		commands := []plugins.Command{{
			Name:        pluginTestBin,
			Description: "Check a tenant",
			Permissions: fixturePermissions([]string{"read:connections"}),
		}}

		answers := map[string]conformanceAnswer{"/api/v2/connections/con_1": {status: http.StatusOK, body: upstream}}

		r, tenant := newConformanceEnv(t, commands, answers, func(builder *registrytest.IndexBuilder) {
			builder.SetSecretFields(registry.SecretFields{
				FormatVersion: registry.SecretFieldsFormatVersion,
				Anywhere:      []string{"client_secret"},
				Paths:         []string{"$.options.bindPassword"},
			})
		})

		require.NoError(t, r.callAs("/api/v2/connections/con_1", pluginTestBin))

		seen := r.observed(t)

		assert.Equal(t, http.StatusOK, seen.Status)

		var body struct {
			Name    string         `json:"name"`
			Options map[string]any `json:"options"`
		}

		require.NoError(t, json.Unmarshal([]byte(seen.Body), &body), seen.Body)

		methods, _ := body.Options["authentication_methods"].(map[string]any)

		assert.Equal(t, "db", body.Name)
		assert.Equal(t, map[string]any{"enabled": true}, methods["password"], "password is not a secret at this path")
		assert.Contains(t, methods, "passkey")
		assert.NotContains(t, seen.Body, "client_secret", "removed at every depth")
		assert.NotContains(t, seen.Body, "bindPassword", "removed by its path")

		for _, value := range []string{"top-secret", "nested-secret", "bind-secret"} {
			assert.NotContains(t, seen.Body, value, "no secret reaches the plugin")
		}

		assert.Equal(t, []string{"bindPassword,client_secret"}, seen.Header.Values("X-Auth0-CLI-Stripped"))

		sent := tenant.sent()
		require.NotEmpty(t, sent, "the call reached the tenant")

		for _, request := range sent {
			assert.Empty(t, request.header.Values("X-Auth0-CLI-Stripped"), "the header is never sent to the tenant")
		}
	})

	t.Run("Granted scopes reach the environment, and are absent when unknown", func(t *testing.T) {
		// The command declares two scopes in an order that is not sorted.
		commands := []plugins.Command{{
			Name:        pluginTestBin,
			Description: "Check a tenant",
			Permissions: fixturePermissions([]string{"read:users", "read:clients"}),
		}}

		tests := []struct {
			name    string
			token   string
			want    string
			present bool
		}{
			{"a token that is not a JWT leaves the variable unset", "session-token-1", "", false},
			{"a token without a scope claim leaves the variable unset", syntheticToken(t, map[string]any{"sub": "user"}), "", false},
			{"the sorted scopes that the command declared and the session has", syntheticToken(t, map[string]any{"scope": "read:logs read:users delete:clients read:clients"}), "read:clients read:users", true},
			{"only the declared scope that the session has", syntheticToken(t, map[string]any{"scope": "read:logs read:users"}), "read:users", true},
			{"known scopes with none of the declared ones give an empty variable", syntheticToken(t, map[string]any{"scope": "read:logs delete:clients"}), "", true},
		}

		for _, test := range tests {
			t.Run(test.name, func(t *testing.T) {
				r, _ := newConformanceEnv(t, commands, nil)
				r.Token = test.token

				require.NoError(t, r.exec(pluginTestBin))

				env := r.report(t).Env

				if !test.present {
					assert.NotContains(t, env, "AUTH0_PLUGIN_GRANTED_SCOPES")
				} else {
					require.Contains(t, env, "AUTH0_PLUGIN_GRANTED_SCOPES")
					assert.Equal(t, test.want, env["AUTH0_PLUGIN_GRANTED_SCOPES"])
				}

				for name, value := range env {
					assert.NotContains(t, value, test.token, "the session token is not in %s", name)
				}
			})
		}
	})

	t.Run("A command that keeps a secret field gets it, and its sibling does not", func(t *testing.T) {
		const upstream = `{"name":"db","client_secret":"top-secret","options":{"bindPassword":"bind-secret"}}`

		keeping := fixturePermissions([]string{"read:connections"})
		keeping.Secrets = []plugins.SecretPermission{{Path: "$.options.bindPassword", Reason: "Compares the bind password."}}

		commands := []plugins.Command{
			{Name: pluginTestBin, Description: "Check a tenant", Permissions: keeping},
			{Name: "other", Description: "Check another thing", Permissions: fixturePermissions([]string{"read:connections"})},
		}

		answers := map[string]conformanceAnswer{"/api/v2/connections/con_1": {status: http.StatusOK, body: upstream}}

		secretFields := func(builder *registrytest.IndexBuilder) {
			builder.SetSecretFields(registry.SecretFields{
				FormatVersion: registry.SecretFieldsFormatVersion,
				Anywhere:      []string{"client_secret"},
				Paths:         []string{"$.options.bindPassword"},
			})
		}

		t.Run("the command that declared it gets the value and the header does not name it", func(t *testing.T) {
			r, _ := newConformanceEnv(t, commands, answers, secretFields)

			require.NoError(t, r.callAs("/api/v2/connections/con_1", pluginTestBin))

			seen := r.observed(t)

			assert.Equal(t, http.StatusOK, seen.Status)
			assert.Contains(t, seen.Body, `"bindPassword":"bind-secret"`)
			assert.NotContains(t, seen.Body, "top-secret", "what it did not declare is still removed")
			assert.Equal(t, []string{"client_secret"}, seen.Header.Values("X-Auth0-CLI-Stripped"))
		})

		t.Run("its sibling gets it removed and named in the header", func(t *testing.T) {
			r, _ := newConformanceEnv(t, commands, answers, secretFields)

			require.NoError(t, r.callAs("/api/v2/connections/con_1", pluginTestBin, "other"))

			seen := r.observed(t)

			assert.Equal(t, http.StatusOK, seen.Status)
			assert.NotContains(t, seen.Body, "bind-secret")
			assert.NotContains(t, seen.Body, "top-secret")
			assert.Equal(t, []string{"bindPassword,client_secret"}, seen.Header.Values("X-Auth0-CLI-Stripped"))
		})
	})

	t.Run("Agent mode shows denied calls", func(t *testing.T) {
		r, tenant := newConformanceEnv(t, conformanceCommands(), nil)

		err := r.callAs("/api/v2/users", pluginTestBin, "--agent-mode", "--code=3")

		require.Error(t, err)
		assert.Equal(t, "plugin_exit", errorReason(err))
		assert.Empty(t, r.stderr.String(), "agent mode prints nothing but the envelope")
		assert.Equal(t, http.StatusForbidden, r.observed(t).Status)
		assert.Empty(t, tenant.paths(), "the denied call never reached the tenant")

		details := detailsOf(t, err)

		assert.Equal(t, 3, details.ExitCode)
		assert.Equal(t, []proxy.DeniedCall{{Kind: proxy.KindScope, Method: "GET", Path: "/api/v2/users", Scope: "read:users", Count: 1}}, details.DeniedCalls)
	})

	t.Run("429 and the rate limit headers pass through", func(t *testing.T) {
		const body = `{"statusCode":429,"error":"Too Many Requests","message":"Global limit has been reached"}`

		limited := http.Header{}

		for name, value := range map[string]string{
			"Retry-After":           "7",
			"X-RateLimit-Limit":     "50",
			"X-RateLimit-Remaining": "0",
			"X-RateLimit-Reset":     "1700000000",
		} {
			limited.Set(name, value)
		}

		r, tenant := newConformanceEnv(t, conformanceCommands(), map[string]conformanceAnswer{
			"/api/v2/clients": {status: http.StatusTooManyRequests, header: limited, body: body},
		})

		for run := 1; run <= 2; run++ {
			require.NoError(t, r.callAs("/api/v2/clients", pluginTestBin), "run %d", run)

			seen := r.observed(t)

			assert.Equal(t, http.StatusTooManyRequests, seen.Status, "run %d", run)
			assert.Equal(t, body, seen.Body, "run %d", run)

			for name := range limited {
				assert.Equal(t, limited.Values(name), seen.Header.Values(name), "run %d: %s", run, name)
			}

			assert.Len(t, tenant.paths(), run, "the tenant is asked once for each call of the plugin, so nothing retries a 429")
		}

		assert.NotContains(t, r.stderr.String(), "Review permissions.scopes", "a rate limit is no scope problem")
	})

	t.Run("A nested command scan secrets runs with its own scopes, shows in help, completion and commands --json, and its parent is a help node", func(t *testing.T) {
		commands := []plugins.Command{
			{
				Name:        pluginTestBin,
				Description: "Check a tenant",
				Output:      conformanceOutput(),
			},
			{
				Name:        "scan secrets",
				Description: "Scan the secrets of the applications",
				Output:      conformanceOutput(),
				Permissions: fixturePermissions([]string{"read:clients"}),
			},
			{
				Name:        "scan users",
				Description: "Scan the users",
				Output:      conformanceOutput(),
				Permissions: fixturePermissions([]string{"read:users"}),
			},
		}

		r, tenant := newConformanceEnv(t, commands, nil)

		t.Run("it runs with its own scopes and not the scopes of its sibling", func(t *testing.T) {
			tests := []struct {
				name  string
				words []string
				path  string
				want  int
			}{
				{"scan secrets reads clients", []string{"scan", "secrets"}, "/api/v2/clients", http.StatusOK},
				{"scan secrets does not read users", []string{"scan", "secrets"}, "/api/v2/users", http.StatusForbidden},
				{"scan users reads users", []string{"scan", "users"}, "/api/v2/users", http.StatusOK},
				{"scan users does not read clients", []string{"scan", "users"}, "/api/v2/clients", http.StatusForbidden},
			}

			for _, test := range tests {
				t.Run(test.name, func(t *testing.T) {
					before := len(tenant.paths())

					require.NoError(t, r.callAs(test.path, append([]string{pluginTestBin}, test.words...)...))

					assert.Equal(t, test.want, r.observed(t).Status)

					if test.want == http.StatusOK {
						assert.Equal(t, []string{test.path}, tenant.paths()[before:])
					} else {
						assert.Len(t, tenant.paths(), before, "a denied call never reaches the tenant")
					}
				})
			}
		})

		t.Run("the plugin gets the words of the command", func(t *testing.T) {
			require.NoError(t, r.exec(pluginTestBin, "scan", "secrets", "--flag"))

			assert.Equal(t, []string{"scan", "secrets", "--flag"}, r.report(t).Args)
		})

		t.Run("help lists it", func(t *testing.T) {
			require.NoError(t, r.exec(pluginTestBin, "--help"))
			assert.Regexp(t, `scan\s+Commands of scan`, r.stdout.String())

			require.NoError(t, r.exec(pluginTestBin, "scan", "--help"))
			assert.Contains(t, r.stdout.String(), "Available Commands:")
			assert.Regexp(t, `secrets\s+Scan the secrets of the applications`, r.stdout.String())
			assert.Regexp(t, `users\s+Scan the users`, r.stdout.String())

			require.NoError(t, r.exec(pluginTestBin, "scan", "secrets", "--help"))
			assert.Contains(t, r.stdout.String(), "Scan the secrets of the applications")
		})

		t.Run("completion offers it", func(t *testing.T) {
			assert.Contains(t, r.completeWords(t, pluginTestBin, ""), "scan")
			assert.ElementsMatch(t, []string{"secrets", "users"}, r.completeWords(t, pluginTestBin, "scan", ""))
		})

		t.Run("commands --json lists it with its own scopes", func(t *testing.T) {
			flat := r.commandNodes(t, true)

			secrets, found := nodeAt(flat, "auth0 checkmate scan secrets")
			require.True(t, found)
			assert.Equal(t, "plugin", secrets.Source)
			assert.True(t, secrets.Runnable)
			assert.Equal(t, []string{"read:clients"}, secrets.RequiredScopes)

			users, found := nodeAt(flat, "auth0 checkmate scan users")
			require.True(t, found)
			assert.Equal(t, []string{"read:users"}, users.RequiredScopes)

			_, found = nodeAt(flat, "auth0 checkmate scan")
			assert.False(t, found, "a parent that only shows help is not a command that runs")

			tree := r.commandNodes(t, false)

			parent, found := nodeAt(tree, "auth0 checkmate scan")
			require.True(t, found)

			var children []string
			for _, child := range parent.Subcommands {
				children = append(children, child.Name)
			}

			assert.ElementsMatch(t, []string{"secrets", "users"}, children)
		})

		t.Run("its parent shows help and does not start the plugin", func(t *testing.T) {
			before := len(tenant.paths())

			require.NoError(t, r.exec(pluginTestBin, "scan"))

			assert.Contains(t, r.stdout.String(), "Available Commands:")
			assert.Contains(t, r.stdout.String(), "secrets")
			assert.Contains(t, r.stdout.String(), "users")
			assert.False(t, r.started(), "the plugin must not run")
			assert.Zero(t, r.logins, "no session is opened")
			assert.Len(t, tenant.paths(), before)
		})
	})

	t.Run("A manifest with all permission lists omitted installs", func(t *testing.T) {
		commands := []plugins.Command{
			{Name: pluginTestBin, Description: "Check a tenant"},
			{Name: "scan", Description: "Scan the users"},
		}

		shapes := []struct {
			name  string
			shape func(command map[string]any)
		}{
			{"no permissions key", func(command map[string]any) { delete(command, "permissions") }},
			{"an empty permissions object", func(command map[string]any) { command["permissions"] = map[string]any{} }},
		}

		for _, test := range shapes {
			t.Run(test.name, func(t *testing.T) {
				e := newPluginEnv(t)
				r := &runEnv{pluginEnv: e, tenant: &fakeTenant{}, Token: "session-token-1", Domain: pluginTestTenant}

				saveTenant(t, config.Tenant{Domain: pluginTestTenant})

				e.cli.Config.DefaultTenant = pluginTestTenant
				e.svc.transport = r.tenant
				e.svc.login = func(_ context.Context, c *cli) error {
					r.logins++
					c.accessToken = r.Token
					c.sessionDomain = r.Domain

					return nil
				}

				manifest := rawFixtureManifest(t, r.platform, "1.0.0", commands, test.shape)

				// The manifest has no permissions at all.
				var parsed plugins.Manifest

				require.NoError(t, json.Unmarshal(manifest, &parsed))
				require.NotContains(t, string(manifest), `"scopes"`)

				record := r.releaseManifest("1.0.0", manifest, parsed)

				r.publishFixture(nil, record)

				t.Run("dev validate accepts it", func(t *testing.T) {
					dev := newDevEnv(t)
					build := writeDevBuild(t, "1.0.0", commands, stubExecutable)

					build.writeManifestText(t, string(manifest))

					require.NoError(t, dev.run("plugin", "dev", "validate", build.Dir, "--json-compact"))
					assert.JSONEq(t, `{"valid":true,"problems":[],"warnings":[]}`, dev.stdout.String())
				})

				e.answer("y\n")

				require.NoError(t, e.run("plugin", "install", pluginTestBin, "--tenant", pluginTestTenant))

				assert.Equal(t, []string{pluginTestID}, e.installedIDs())
				assert.Equal(t, map[string]string{pluginTestTenant: record.PermissionsHash}, e.approvedHashes(pluginTestID))

				for _, args := range [][]string{{pluginTestBin}, {pluginTestBin, "scan"}} {
					require.NoError(t, r.exec(args...), args)

					assert.Equal(t, args[1:], r.report(t).Args)
				}
			})
		}
	})
}

// rawFixtureManifest returns the plugin.json of a version of the fixture plugin
// as text, after the shape function changed the JSON object of each command. A
// command that has no permissions in plugins.Command is written without them, so
// the function can also add an empty object.
func rawFixtureManifest(t *testing.T, platform plugins.Platform, version string, commands []plugins.Command, shape func(command map[string]any)) []byte {
	t.Helper()

	data, err := json.Marshal(fixtureManifest(platform, version, commands))
	require.NoError(t, err)

	var document map[string]any

	require.NoError(t, json.Unmarshal(data, &document))

	items, ok := document["commands"].([]any)
	require.True(t, ok)

	for _, item := range items {
		command, ok := item.(map[string]any)
		require.True(t, ok)

		shape(command)
	}

	data, err = json.Marshal(document)
	require.NoError(t, err)

	return data
}

// releaseManifest is releaseFixture for a plugin.json that is given as text. The
// record has the permissions and commands that the parsed manifest has, as the
// registry requires.
func (r *runEnv) releaseManifest(version string, manifest []byte, parsed plugins.Manifest) registry.VersionRecord {
	r.t.Helper()

	record := registrytest.NewVersion(version)
	record.Platforms = parsed.Platforms
	record.Permissions = parsed.Permissions()
	record.Commands = parsed.ConsentCommands()
	record = registrytest.Seal(record)

	bin := registrytest.BinName(r.platform, pluginTestBin)
	archive := fixtureArchive(r.t, bin, manifest)
	path := "/auth0/auth0-cli-plugins/releases/download/v" + version + "/" + pluginTestBin + ".zip"

	record.Artifacts = []registry.Artifact{
		registrytest.NewArtifact(r.platform, "https://github.com"+path, registry.ArtifactFormatZip, bin, archive),
	}

	r.server.Set(path, archive)

	return record
}
