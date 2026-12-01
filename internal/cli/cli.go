package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/auth0/auth0-cli/internal/analytics"
	"github.com/auth0/auth0-cli/internal/ansi"
	"github.com/auth0/auth0-cli/internal/auth0"
	"github.com/auth0/auth0-cli/internal/config"
	"github.com/auth0/auth0-cli/internal/display"
	"github.com/auth0/auth0-cli/internal/iostream"
	"github.com/auth0/auth0-cli/internal/prompt"
)

const userAgent = "Auth0 CLI"

// cli provides all the foundational things for all the commands in the CLI,
// specifically:
//
// 1. A management API instance (e.g. go-auth0/auth0)
// 2. A renderer (which provides ansi, coloring, etc).
//
// In addition, it stores a reference to all the flags passed, e.g.:
//
// 1. --json
// 2. --csv
// 3. --tenant
// 4. --debug.
type cli struct {
	// The error for a help request that turns out to be an unknown subcommand,
	// so Execute can fail with it instead of printing help.
	helpErr error

	// Core primitives exposed to command builders.
	api      *auth0.API
	apiv3    *auth0.APIV3
	renderer *display.Renderer
	tracker  *analytics.Tracker

	// Builds the plugin service when a plugin command first needs it. When it
	// is nil the real one is built. Tests set it to inject a fake.
	plugins func() (*pluginService, error)

	// Set of flags which are user specified.
	debug               bool
	tenant              string
	tenantExplicit      bool
	json                bool
	jsonCompact         bool
	csv                 bool
	force               bool
	noInput             bool
	noColor             bool
	agentMode           bool
	detectedAgent       string
	executedCommandPath string

	// The transport of the Management API clients, so a command can see or keep their requests.
	transport *switchableTransport

	// The access token and tenant domain of the session that
	// setupWithAuthentication opened, kept in memory only, so that a plugin run
	// can hand the token to its proxy without reading the keyring again. They are
	// empty until a session was set up. The token must never be printed.
	accessToken   string
	sessionDomain string

	// The names of the installed plugins that a core command shadows, with the
	// plugin ID, see registerPluginCommands.
	shadowedPlugins map[string]string

	// DoubleDashGuarded is set when guardDoubleDash added a second bare "--" that
	// the pre-run hook of a plugin command has to take out again.
	doubleDashGuarded bool

	// The names of the linked plugins that a core command shadows, with the plugin
	// ID, and the file of the links with the error that made it unusable, when
	// dev mode is on and the file could not be read. See registerPluginCommands.
	shadowedLinks map[string]string
	devLinksPath  string
	devLinksErr   error

	// The plugin command that is running, which its pre-run hook sets, and the
	// version of the plugin once its files were verified. It is what the telemetry
	// of a plugin run reads, see trackPluginRun. It is nil for every other command.
	pluginRun *pluginRunIdentity

	Config config.Config
}

// setupWithAuthentication will fetch the tenant from the config.json
// and regenerate its access token if needed. The access token will
// then be used to configure an instance of the Auth0 Management SDK.
func (c *cli) setupWithAuthentication(ctx context.Context) error {
	// Opt-in, non-persistent env auth for agents, CI, and sandboxes without
	// keychain access. Validate the mode first so a typo cannot fall through to the
	// saved login while the caller expects env credentials.
	if err := validateAuthMode(os.Getenv); err != nil {
		return err
	}
	if envAuthEnabled(os.Getenv) {
		return c.setupWithEnvAuthentication(ctx)
	}

	// Validate that we have at least one tenant that we can use.
	if err := c.Config.Validate(); err != nil {
		// No saved login but env credentials are present. For a non-interactive
		// caller, point at enabling env auth mode so it can retry.
		if _, kind := envCredentialsAvailable(os.Getenv); c.noInput && kind != envCredentialNone {
			return fmt.Errorf("%w. %s", err, envAuthSetupHint(os.Getenv))
		}
		return err
	}

	// If we didn't pass any tenant through the
	// flags we're going to use the default one.
	if c.tenant == "" {
		c.tenant = c.Config.DefaultTenant
	}

	// Get the tenant from the config.
	tenant, err := c.Config.GetTenant(c.tenant)
	if err != nil {
		return err
	}

	// Returns the validated token so the keyring is read only once; re-auth
	// branches below refresh accessToken from the freshly stored token.
	accessToken, err := tenant.CheckAuthenticationStatus()
	var scopesErr config.ErrTokenMissingRequiredScopes
	if errors.As(err, &scopesErr) {
		missing := strings.Join(scopesErr.MissingScopes, ", ")
		c.renderer.Warnf("Required scopes have changed (missing: %s). Please log in to re-authorize the CLI.\n", missing)

		// In --no-input mode (which agent mode enables) the interactive
		// device-code re-auth would block indefinitely waiting for a human to
		// approve in a browser. Fail fast with a machine-readable scope error
		// instead, so a non-interactive caller gets a parseable failure rather
		// than a silent hang and can re-authorize explicitly.
		if c.noInput {
			return authError{
				err: fmt.Errorf(
					"missing required scopes (%s) and --no-input is set; "+
						"run 'auth0 login --scopes %s' to re-authorize",
					missing, strings.Join(scopesErr.MissingScopes, ","),
				),
				reason: "missing_scopes",
			}
		}

		tenant, err = RunLoginAsUser(ctx, c, scopesErr.MissingScopes, "")
		if err != nil {
			return authError{err: err, reason: "login_failed"}
		}

		// A fresh login just stored a new token; read it once for SDK setup.
		accessToken = tenant.GetAccessToken()
	}

	if errors.Is(err, config.ErrInvalidToken) || errors.Is(err, config.ErrStoredTokenUnavailable) {
		storedTokenUnavailable := errors.Is(err, config.ErrStoredTokenUnavailable)
		if tenant.IsAuthenticatedWithDeviceCodeFlow() {
			if storedTokenUnavailable {
				c.renderer.Warnf("The saved access token could not be read; your system keychain may be locked or inaccessible.")
			} else {
				c.renderer.Warnf("Your user login session has expired.")
			}
			c.renderer.Warnf("Please log in to re-authorize the CLI.\n")

			// In --no-input mode, fail immediately instead of hanging on an interactive prompt.
			if c.noInput {
				if storedTokenUnavailable {
					return authError{
						err: fmt.Errorf(
							"the saved access token could not be read and --no-input is set; the system keychain "+
								"may be locked or inaccessible; %s. Otherwise run 'auth0 login' with keychain access",
							envAuthSetupHint(os.Getenv),
						),
						reason: "stored_token_unavailable",
					}
				}

				return authError{
					err: fmt.Errorf(
						"auth token expired and --no-input is set; run 'auth0 login' to re-authenticate",
					),
					reason: "session_expired",
				}
			}

			// Determine tenant domain for login.
			tenantDomain := ""
			if c.Config.DefaultTenant != "" {
				if prompt.Confirm(fmt.Sprintf("Continue login with default tenant '%s'?", c.Config.DefaultTenant)) {
					tenantDomain = c.Config.DefaultTenant
				}
			}

			tenant, err = RunLoginAsUser(ctx, c, tenant.GetExtraRequestedScopes(), tenantDomain)
			if err != nil {
				return authError{err: err, reason: "login_failed"}
			}
		} else if err := refreshClientCredentials(ctx, &tenant); err != nil {
			return err
		}

		if err := c.Config.AddTenant(tenant); err != nil {
			return configPersistError(err)
		}

		// The device re-login or client-credential regeneration above stored a new
		// token; read it once for SDK setup.
		accessToken = tenant.GetAccessToken()
	}

	if errors.Is(err, config.ErrMalformedToken) {
		return authError{
			err: fmt.Errorf("authentication token is corrupted, please run: %s\n\n%s",
				ansi.Cyan("auth0 logout && auth0 login"),
				ansi.Yellow("Note: Token handling was enhanced in v1.18.0+ to prevent malformed tokens."),
			),
			reason: "token_malformed",
		}
	}

	// Reuse the token resolved above across both SDK clients so the keyring is not
	// read again here.
	return c.initManagementClients(tenant.Domain, accessToken)
}

// refreshClientCredentials gets a new access token for a tenant that logged in
// with client credentials. It needs no person, so it can run without a terminal.
func refreshClientCredentials(ctx context.Context, tenant *config.Tenant) error {
	if err := tenant.RegenerateAccessToken(ctx); err != nil {
		errorMessage := fmt.Errorf(
			"failed to fetch access token using client credentials: %w\n\n"+
				"This may occur if the designated Auth0 application has been deleted, "+
				"the client secret has been rotated or previous failure to store client "+
				"secret in the keyring.\n\n"+
				"Please re-authenticate by running: %s",
			err,
			ansi.Bold("auth0 login --domain <tenant-domain> --client-id <client-id> --client-secret <client-secret>"),
		)
		return authError{err: errorMessage, reason: "credentials_refresh_failed"}
	}

	return nil
}

// initManagementClients builds the Management API clients of the tenant from an
// access token that was already resolved, so the keyring is not read again.
func (c *cli) initManagementClients(domain, accessToken string) error {
	c.transport = &switchableTransport{base: customClientWithRetries(c.invokerMetadataHeaderValue()).Transport}
	httpClient := &http.Client{Transport: c.transport}

	api, err := initializeManagementClient(domain, accessToken, httpClient)
	if err != nil {
		return authError{err: err, reason: "client_init_failed"}
	}

	apiv3, err := initializeManagementClientV3(domain, accessToken, httpClient)
	if err != nil {
		return authError{err: err, reason: "client_init_failed"}
	}

	c.api = auth0.NewAPI(api)
	c.apiv3 = auth0.NewAPIV3(apiv3)

	// Kept in memory only, so a plugin run can hand the session to its proxy.
	c.accessToken = accessToken
	c.sessionDomain = domain

	return nil
}

func (c *cli) configureRenderer() {
	c.renderer.Tenant = c.tenant

	// In agent mode stderr is machine-clean: human diagnostics are suppressed so
	// the only thing an agent sees there is the JSON error envelope on failure.
	c.renderer.AgentMode = c.agentMode

	if c.json {
		c.renderer.Format = display.OutputFormatJSON
	}

	if c.jsonCompact {
		c.renderer.Format = display.OutputFormatJSONCompact
	}

	if c.csv {
		c.renderer.Format = display.OutputFormatCSV
	}
}

func canPrompt(cmd *cobra.Command) bool {
	noInput, err := cmd.Root().Flags().GetBool("no-input")
	if err != nil {
		return false
	}

	return iostream.IsInputTerminal() && iostream.IsOutputTerminal() && !noInput
}

// errDestructiveNoConfirm is returned when a destructive command is run in agent
// mode without --force, so agents must opt in explicitly instead of deleting silently.
var errDestructiveNoConfirm = errors.New(
	"this is a destructive command; re-run with --force to proceed without a confirmation prompt",
)

// noLocalFlagSet returns true if no local flags (excluding global flags) are set for the command.
func noLocalFlagSet(cmd *cobra.Command) bool {
	localFlagIsSet := false
	cmd.LocalFlags().VisitAll(func(f *pflag.Flag) {
		if f.Changed && f.Name != "json" && f.Name != "json-compact" && f.Name != "tenant" && f.Name != "force" && f.Name != "debug" && f.Name != "no-color" {
			localFlagIsSet = true
			return
		}
	})

	return !localFlagIsSet
}

func prepareInteractivity(cmd *cobra.Command) {
	// Completion runs on the flags of the command that is completed, which it
	// shares. Marking them would make cobra offer the global flags as required
	// flags when a value is completed.
	if cmd.Name() == cobra.ShellCompRequestCmd || cmd.Name() == cobra.ShellCompNoDescRequestCmd {
		return
	}

	// A bypass flag carries the payload itself, so skip per-flag required validation.
	if canPrompt(cmd) || !iostream.IsInputTerminal() || hasRequiredBypassFlag(cmd) {
		cmd.Flags().VisitAll(func(flag *pflag.Flag) {
			_ = cmd.Flags().SetAnnotation(flag.Name, cobra.BashCompOneRequiredFlag, []string{"false"})
		})
	}
}
