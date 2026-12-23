package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/auth0/auth0-cli/internal/analytics"
	"github.com/auth0/auth0-cli/internal/ansi"
	"github.com/auth0/auth0-cli/internal/buildinfo"
	"github.com/auth0/auth0-cli/internal/config"
	"github.com/auth0/auth0-cli/internal/display"
	"github.com/auth0/auth0-cli/internal/instrumentation"
	"github.com/auth0/auth0-cli/internal/iostream"
	"github.com/auth0/auth0-cli/internal/plugins/runner"
)

const rootShort = "Build, manage and test your Auth0 integrations from the command line."

const rootLong = `Build, manage and test your Auth0 integrations from the command line.

## For Agents and Automation

The Auth0 CLI now includes features for AI agents and automation:

  • Schema Discovery: Use the '--schema' flag on a create/update command to print
    its request payload schema. Add '--json' for machine-readable output.
    Example: auth0 actions create --schema --json

  • JSON Input: Use '--data' flag for programmatic resource creation/updates
    Example: auth0 actions create --data @action.json

  • Schema Validation: JSON inputs are validated locally before API calls
    Example: auth0 actions create --data '{"name":"my-action",...}'

See 'auth0 <resource> --help' for details on specific resources.
To find a command without reading this whole help, run 'auth0 commands <resource>'
to list the commands for one area, or 'auth0 commands --flat' to list every command.
For agent integration guide, visit: https://github.com/auth0/auth0-cli`

// agentModeHelp describes agent mode in one place. It is shown in the root help,
// both the human text and the JSON help an agent reads, so the CLI never has to
// re-announce the mode on every command it runs.
const agentModeHelp = `## Agent Mode

Agent mode makes every command's output machine-readable. The CLI enables it
automatically when it detects an AI agent. Force it with '--agent-mode' (or
AUTH0_AGENT_MODE=true) and turn it off with '--agent-mode=false' (or
AUTH0_AGENT_MODE=false).

In agent mode the CLI:

  • Prints results to stdout as JSON, and streams (for example 'auth0 logs tail')
    as newline-delimited JSON, one object per line.
  • Keeps stderr clean: human hints and progress messages are suppressed, so on
    success stderr is empty and on failure it carries only a JSON error envelope
    ({"error":{"code","reason","message","status","details"}}). Because that envelope
    is the only thing on stderr, even a merged stdout+stderr stream stays parseable.
  • Disables interactive prompts and colors.
  • Prefers machine (client-credentials) login, which needs no browser:
    'auth0 login --domain <domain> --client-id <id> --client-secret <secret>'.
    A bare 'auth0 login' still works but requires a human: the CLI emits the device
    verification URL and code as a JSON object on stdout, then waits while a person
    approves it in a browser.
  • Exits 0 on success and 130 when interrupted. A plugin that ends with a non-zero
    exit code makes the CLI exit with that code; every other failure exits 1, so
    scripts that treat any non-zero exit as failure keep working. The specific
    failure class (usage, auth, validation, not_found, conflict, rate_limit, api, plugin) is carried
    by the JSON error envelope's "code" field, not by the exit code.`

const panicMessage = `
!!     Uh oh. Something went wrong.
!!     If this problem keeps happening feel free to report an issue at
!!
!!     https://github.com/auth0/auth0-cli/issues/new/choose
`

var ciEnvironmentVariables = []string{
	"CI",
	"GITHUB_ACTIONS",
	"GITLAB_CI",
	"BUILDKITE",
	"CIRCLECI",
	"BUILD_ID",
	"JENKINS_URL",
	"TEAMCITY_VERSION",
	"TRAVIS",
	"TF_BUILD",
	"BITBUCKET_BUILD_NUMBER",
	"APPVEYOR",
	"DRONE",
	"CODEBUILD_BUILD_ID",
}

// Execute is the primary entrypoint of the CLI app.
func Execute() {
	cli := &cli{
		renderer: display.NewRenderer(),
		tracker:  analytics.NewTracker(),
	}

	// Prevent sorting of commands.
	cobra.EnableCommandSorting = false

	rootCmd := buildRootCmd(cli)
	rootCmd.SetUsageTemplate(namespaceUsageTemplate())

	// Wrap flag-parse errors so they classify as usage failures in the JSON
	// error envelope (the process exit code stays the generic 1).
	rootCmd.SetFlagErrorFunc(wrapFlagError)

	addPersistentFlags(rootCmd, cli)
	addSubCommands(rootCmd, cli)

	enforceUnknownSubcommand(rootCmd)

	overrideHelpAndVersionFlagText(rootCmd)

	defer func() {
		if v := recover(); v != nil {
			err := fmt.Errorf("panic: %v", v)

			if !instrumentation.ReportException(err) {
				// Development / no crash-reporting build: re-panic so the developer
				// sees the full stack trace.
				panic(v)
			}

			// Release build: a recovered panic is still a failure. Report it on
			// stderr (as a JSON envelope in JSON/agent mode) and exit non-zero, so
			// it never masquerades as success or corrupts JSON written to stdout.
			if cli.wantsJSONError() {
				cli.renderer.ErrorJSON(buildErrorEnvelope(err))
			} else {
				fmt.Fprint(iostream.Messages, panicMessage)
			}
			os.Exit(exitGeneric) // nolint:gocritic
		}
	}()

	// Resolve agent mode up front so it is known on every path, including a bare
	// `--help` (which skips PersistentPreRunE) and a flag-parse error (which fails
	// before it). Real commands re-read the parsed flag in applyAgentModeDefaults.
	cli.agentMode = resolveAgentMode(cli.agentClientName(), os.Args[1:])

	// Render command help as JSON in agent/JSON mode by routing through Cobra's help
	// func, which fires for `--help`, the `help` subcommand, and a bare namespace
	// (its RunE calls Help()), always with the target command already resolved and its
	// flags parsed. The human help func is preserved for everyone else.
	defaultHelpFunc := rootCmd.HelpFunc()
	rootCmd.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		// `auth0 apps grants --help`: the token after a namespace is not a command,
		// so report it (with suggestions) instead of printing the namespace's help.
		if unknownCmd, ok := unknownSubcommandFromHelp(cmd); ok {
			cli.helpErr = unknownCmd
			return
		}

		if !cli.wantsJSONHelp() {
			defaultHelpFunc(cmd, args)
			return
		}
		renderCommandHelpJSON(cmd, cli.jsonCompact)
	})

	// The one help case the help func cannot reach is an explicit --json on a
	// namespace, which has no such flag, so Cobra would reject it before help runs.
	if renderNamespaceJSONHelp(rootCmd, os.Args[1:]) {
		return
	}

	// Platform specific terminal initialization:
	// this should run for all commands,
	// for most of the architectures there's no requirements.
	ansi.InitConsole()

	rootCmd.SetArgs(cli.guardDoubleDash(rootCmd, os.Args[1:]))

	cancelCtx := contextWithCancel()
	err := classifyRequiredFlagError(rootCmd.ExecuteContext(cancelCtx))

	// A command that is not found may be a plugin that is in the registry but is not
	// installed.
	err = cli.offerPluginInstall(rootCmd, buildinfo.FeatureVersion(), err)

	// A command that held the interrupt has stopped what it started by now.
	if interrupted(cancelCtx) {
		os.Exit(finishInterrupted(cli, err)) // nolint:gocritic
	}

	if err == nil && cli.helpErr != nil {
		err = cli.helpErr
	}
	trackCommandOutcome(cli, err)

	timeoutCtx, cancel := context.WithTimeout(cancelCtx, 3*time.Second)
	defer cancel()
	cli.tracker.Wait(timeoutCtx) // No event should be tracked after this has run.

	if err != nil {
		os.Exit(finishWithError(cli, err)) // nolint:gocritic
	}
}

// interruptedTrackingWait is how long the process waits for the event of an
// interrupted plugin run to be sent before it exits.
const interruptedTrackingWait = time.Second

// finishInterrupted ends a command that Ctrl-C interrupted, and returns the exit
// code of the process, which is always 130. Most commands end at once and report
// nothing. A plugin run is different: the plugin was stopped on purpose and may
// have made calls that were denied, so a script reads the plugin_interrupted
// error with those calls in JSON and agent mode, and the run is counted as one
// that was interrupted. A person gets nothing more than before. The context of
// the command is already cancelled by now, so the event gets one of its own, and
// the wait for it is short.
func finishInterrupted(cli *cli, err error) int {
	if cli.pluginRun == nil {
		return exitInterrupted
	}

	// The error says the code that the process really exits with.
	if failed, ok := errors.AsType[pluginError](err); ok {
		failed.processCode = exitInterrupted
		err = failed
	}

	if err != nil && cli.wantsJSONError() {
		cli.renderer.ErrorJSON(buildErrorEnvelope(err))
	}

	if cli.tracker != nil {
		trackCommandOutcome(cli, err)

		ctx, cancel := context.WithTimeout(context.Background(), interruptedTrackingWait)
		defer cancel()

		cli.tracker.Wait(ctx)
	}

	return exitInterrupted
}

// reportException sends an error to crash reporting. It is a variable so that a
// test can see whether an error was sent.
var reportException = instrumentation.ReportException

// finishWithError reports the error of the command and returns the exit code of the
// process. In JSON and agent mode the error envelope goes to stderr. Otherwise the
// error is printed for a human, except when a plugin exited with a non-zero code:
// the plugin printed its own message then, and a line of the CLI would only repeat
// it. That exit is the plugin's result and not a failure of the CLI, so it is not
// sent to crash reporting either.
func finishWithError(cli *cli, err error) int {
	_, pluginExited := pluginExitCode(err)

	switch {
	case cli.wantsJSONError():
		cli.renderer.ErrorJSON(buildErrorEnvelope(err))
	case !pluginExited:
		renderErrorMessage(cli.renderer, err)
	}

	if !pluginExited {
		reportException(err)
	}

	return exitCodeForError(err)
}

// unknownSubcommandFromHelp detects a help request that carries an unknown
// subcommand on a namespace. Cobra handles --help before it validates positional
// args, so without this the mistyped token would be silently swallowed.
func unknownSubcommandFromHelp(cmd *cobra.Command) (unknownCommandError, bool) {
	if cmd.Annotations[unknownSubcommandAnnotation] != "true" {
		return unknownCommandError{}, false
	}

	positionals := cmd.Flags().Args()
	if len(positionals) == 0 {
		return unknownCommandError{}, false
	}

	return unknownCommandError{
		token:       positionals[0],
		parent:      cmd.CommandPath(),
		suggestions: commandSuggestions(cmd, positionals),
	}, true
}

// wantsJSONError reports whether a failing command should emit the machine-readable
// JSON error envelope instead of a human message. It honors agent mode and the
// JSON output flags, and also covers usage/parse errors that fail before the
// renderer's format is configured.
func (c *cli) wantsJSONError() bool {
	return c.agentMode || c.json || c.jsonCompact ||
		c.renderer.Format == display.OutputFormatJSON ||
		c.renderer.Format == display.OutputFormatJSONCompact
}

// wantsJSONHelp reports whether command help should be emitted as the machine-readable
// JSON tree instead of Cobra's human help. It mirrors wantsJSONError: agent mode (from
// the flag, env, or detection, resolved before Cobra runs) or an explicit JSON output
// flag. Because agent mode is resolved up front in Execute, this is valid even on the
// `--help` path, which skips PersistentPreRunE.
func (c *cli) wantsJSONHelp() bool {
	return c.agentMode || c.json || c.jsonCompact
}

func buildRootCmd(cli *cli) *cobra.Command {
	rootCmd := &cobra.Command{
		Use:           "auth0",
		SilenceUsage:  true,
		SilenceErrors: true,
		Short:         rootShort,
		Long:          rootLong + "\n\n" + agentModeHelp + "\n\n" + getLogin(cli),
		Version:       buildinfo.GetVersionWithCommit(),
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			cli.executedCommandPath = cmd.CommandPath()

			applyAgentModeDefaults(cli, cmd)

			ansi.Initialize(cli.noColor)
			prepareInteractivity(cmd)
			cli.configureRenderer()
			cli.warnShadowedPlugin(cmd)

			// Namespace commands (e.g. `auth0 actions`) never call the API
			// themselves; they only print help or reject an unknown
			// subcommand, so they must not force authentication. A plugin command
			// logs in itself, once it knows that the plugin may run.
			if cmd.HasSubCommands() || !commandRequiresAuthentication(cmd.CommandPath()) || cmd.Annotations[skipAuthAnnotation] == "true" {
				return nil
			}

			// --schema prints a public OpenAPI schema and `mcp init --sample` writes a
			// local file; both return before any API call, so they need no session.
			if schemaRequested(cmd) || mcpSampleRequested(cmd) {
				return nil
			}

			// Record whether --tenant was explicitly passed; env auth mode uses this
			// to reject a --tenant that conflicts with AUTH0_DOMAIN.
			cli.tenantExplicit = cmd.Flags().Changed("tenant")

			if err := cli.setupWithAuthentication(cmd.Context()); err != nil {
				return err
			}

			return nil
		},
	}

	return rootCmd
}

// wrapFlagError classifies a flag-parse failure as a usage error for the JSON
// error envelope. On a command group an unknown flag usually rides along with a
// mistyped subcommand (for example `auth0 actions lst --json`); pflag records the
// leftover positional before it fails on the flag, so we surface both problems at
// once: the unknown command (the likely root cause) and the unknown flag.
// classifyRequiredFlagError wraps cobra's missing-required-flag error as a usage
// error so it classifies consistently in analytics and the JSON envelope. Cobra
// returns this error directly from ValidateRequiredFlags, bypassing the
// FlagErrorFunc that wrapFlagError is registered on, so it would otherwise reach
// the top level as an unclassified "unknown" error.
func classifyRequiredFlagError(err error) error {
	if err == nil {
		return nil
	}

	var usageErr usageError
	if errors.As(err, &usageErr) {
		return err
	}

	if strings.HasPrefix(err.Error(), "required flag(s) ") {
		return usageError{err: err, reason: "required_flag"}
	}

	return err
}

func wrapFlagError(cmd *cobra.Command, err error) error {
	if cmd.HasSubCommands() {
		if positionals := cmd.Flags().Args(); len(positionals) > 0 {
			return unknownCommandError{
				token:       positionals[0],
				parent:      cmd.CommandPath(),
				suggestions: commandSuggestions(cmd, positionals),
				also:        err,
			}
		}
	}

	return usageError{err: err}
}

// enforceUnknownSubcommand makes namespace (parent) commands reject an unknown
// subcommand with a usage error (classified as "usage" in the JSON envelope, exit
// code 1) instead of silently printing help and exiting 0. Cobra treats a
// non-runnable parent as a help request before it ever validates positional args,
// so a plain `Args`/`cobra.NoArgs` on the parent never fires. To close that gap we
// make each namespace runnable — its RunE just prints help, preserving the bare
// `auth0 <group>` behavior — and give it an Args validator that rejects any
// leftover token as an unknown command. The Args check runs before
// PersistentPreRunE, so a typo like `auth0 actions lst` fails fast without
// attempting authentication.
//
// Unknown flags are not whitelisted either: an unrecognized flag on a namespace
// (for example `auth0 actions --bogus`) fails at flag parsing as a usage error
// (exit code 1) rather than being swallowed into a help screen that exits 0. A
// bare namespace with only known flags (such as `--debug`) still prints help.
func enforceUnknownSubcommand(cmd *cobra.Command) {
	for _, sub := range cmd.Commands() {
		enforceUnknownSubcommand(sub)
	}

	// Leaf commands and namespaces that already define their own run behavior
	// are left untouched.
	if !cmd.HasSubCommands() || cmd.Runnable() {
		return
	}

	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[unknownSubcommandAnnotation] = "true"

	cmd.Args = func(c *cobra.Command, args []string) error {
		if len(args) == 0 {
			return nil
		}
		return unknownCommandError{
			token:       args[0],
			parent:      c.CommandPath(),
			suggestions: commandSuggestions(c, args),
		}
	}
	cmd.RunE = func(c *cobra.Command, _ []string) error {
		return c.Help()
	}
}

// unknownSubcommandAnnotation marks a namespace whose unknown subcommands are
// rejected as errors (see enforceUnknownSubcommand).
const unknownSubcommandAnnotation = "unknown-subcommand-enforced"

// commandSuggestions returns "did you mean" candidates for a mistyped command,
// where args are the positionals left over after the parent, so args[0] is the
// mistyped token. Rejecting an unknown (sub)command as an error means Cobra's own
// suggestion output never runs, so we ask for the same candidates it would, using
// the minimum edit distance of 2 that Cobra applies by default. Every candidate is
// returned as a full command path.
func commandSuggestions(cmd *cobra.Command, args []string) []string {
	if cmd.DisableSuggestions || len(args) == 0 {
		return nil
	}
	if cmd.SuggestionsMinimumDistance <= 0 {
		cmd.SuggestionsMinimumDistance = 2
	}

	var suggestions []string
	for _, name := range cmd.SuggestionsFor(args[0]) {
		suggestions = append(suggestions, cmd.CommandPath()+" "+name)
	}

	// Cobra only defines `help` on the root, so `auth0 apps help [command]` points
	// to `auth0 help apps [command]`.
	if strings.EqualFold(args[0], "help") {
		suggestions = append(suggestions, helpSuggestion(cmd, args[1:]))
	}

	return appendTopLevelSuggestions(cmd, args, suggestions)
}

// helpSuggestion returns the root help command for cmd, or for the subcommand
// named at the start of rest when it resolves. Arguments after a resolved
// subcommand are ignored, and an unresolved name is dropped, because
// `auth0 help` silently falls back to the namespace's help for it.
func helpSuggestion(cmd *cobra.Command, rest []string) string {
	target := cmd
	if len(rest) > 0 {
		if found, _, err := cmd.Find(rest); err == nil {
			target = found
		}
	}

	root := cmd.Root()
	suggestion := root.Name() + " help"

	// The root has no path below itself, so there is nothing more to add.
	if path := strings.TrimSpace(strings.TrimPrefix(target.CommandPath(), root.CommandPath())); path != "" {
		suggestion += " " + path
	}

	return suggestion
}

// appendTopLevelSuggestions adds top-level commands that the mistyped token
// deliberately points to, for a command looked for under the wrong parent such
// as `auth0 apps grants`, where the real command is `auth0 client-grants`.
// Cobra's own suggestions only consider the parent's children, so they can never
// find it. If the remaining args also resolve under the suggested command (for
// example `apps grants create`), the deeper command is suggested instead.
func appendTopLevelSuggestions(cmd *cobra.Command, args []string, suggestions []string) []string {
	root := cmd.Root()
	token := strings.ToLower(args[0])

	for _, top := range root.Commands() {
		if top.Hidden || top == cmd || !matchesCommandToken(top, token) {
			continue
		}

		topPath := top.CommandPath()
		path := topPath
		if found, rest, err := root.Find(append([]string{top.Name()}, args[1:]...)); err == nil && len(rest) == 0 {
			path = found.CommandPath()
		}

		// The deeper command replaces the top-level one, which may already be
		// there from Cobra's own suggestions at the root.
		if path != topPath {
			suggestions = slices.DeleteFunc(suggestions, func(s string) bool { return s == topPath })
		}

		if !slices.Contains(suggestions, path) {
			suggestions = append(suggestions, path)
		}
	}

	return suggestions
}

// matchesCommandToken reports whether a top-level command should be suggested for
// a token typed elsewhere. Only deliberate matches count: an alias the command
// defines (even a plain word such as mfa or organizations), a name listed in the
// command's SuggestFor, or a hyphenated command name typed in full (such as
// client-grants). Other plain command names like login or users are left out,
// because they are often meant for a different command and would make the hint
// noisy. A mistyped help is handled separately in commandSuggestions.
func matchesCommandToken(cmd *cobra.Command, token string) bool {
	return slices.Contains(cmd.Aliases, token) ||
		slices.Contains(cmd.SuggestFor, token) ||
		(cmd.Name() == token && strings.Contains(token, "-"))
}

func commandRequiresAuthentication(invokedCommandName string) bool {
	commandsWithNoAuthRequired := []string{
		"auth0 " + cobra.ShellCompRequestCmd,
		"auth0 commands",
		"auth0 completion",
		"auth0 docs search",
		"auth0 help",
		"auth0 login",
		"auth0 logout",
		"auth0 poppy doctor",
		"auth0 tenants use",
		"auth0 tenants list",
		"auth0 skills install",
		"auth0 agent skills install",
	}

	for _, cmd := range commandsWithNoAuthRequired {
		if cmd == invokedCommandName {
			return false
		}
	}

	// The plugin commands work from the registry, the plugins directory and the
	// tenant name, so none of them needs a session. The path is built from the
	// command name, so the plugins alias takes this branch too.
	if invokedCommandName == pluginCommandPath || strings.HasPrefix(invokedCommandName, pluginCommandPath+" ") {
		return false
	}

	return true
}

// agentClientName caches detectAgent so mode resolution and telemetry share one lookup.
func (c *cli) agentClientName() string {
	if c.detectedAgent == "" {
		c.detectedAgent = detectAgent(iostream.IsInputTerminal() && iostream.IsOutputTerminal())
	}
	return c.detectedAgent
}

// applyAgentModeDefaults, when agent mode is on, defaults to JSON output with prompts and colors off unless those flags were explicitly set.
func applyAgentModeDefaults(cli *cli, cmd *cobra.Command) {
	if !cli.agentMode {
		return
	}

	if !anyFlagChanged(cmd, "json", "json-compact", "csv") {
		cli.json = true
	}
	if !flagChanged(cmd, "no-input") {
		cli.noInput = true
	}
	if !flagChanged(cmd, "no-color") {
		cli.noColor = true
	}
}

// agentModeEnvVar explicitly enables (true) or disables (false) agent mode, overriding auto-detection.
const agentModeEnvVar = "AUTH0_AGENT_MODE"

// resolveAgentMode reports agent mode: an explicit --agent-mode flag wins, then AUTH0_AGENT_MODE (true/false), then a detected agent client.
// The arguments after a bare "--" are not read, as they belong to a plugin.
func resolveAgentMode(agentClient string, args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			break
		}

		if arg == "--agent-mode" {
			return true
		}
		if value, found := strings.CutPrefix(arg, "--agent-mode="); found {
			if enabled, err := strconv.ParseBool(value); err == nil {
				return enabled
			}
		}
	}

	if raw := strings.TrimSpace(os.Getenv(agentModeEnvVar)); raw != "" {
		if enabled, err := strconv.ParseBool(raw); err == nil {
			return enabled
		}
	}

	switch agentClient {
	case "human", "unknown":
		return false
	default:
		return true
	}
}

func flagChanged(cmd *cobra.Command, name string) bool {
	f := cmd.Flags().Lookup(name)
	return f != nil && f.Changed
}

func anyFlagChanged(cmd *cobra.Command, names ...string) bool {
	for _, name := range names {
		if flagChanged(cmd, name) {
			return true
		}
	}
	return false
}

func addPersistentFlags(rootCmd *cobra.Command, cli *cli) {
	rootCmd.PersistentFlags().StringVar(&cli.tenant,
		"tenant", cli.Config.DefaultTenant, "Specific tenant to use.")

	rootCmd.PersistentFlags().BoolVar(&cli.debug,
		"debug", false, "Enable debug mode.")

	rootCmd.PersistentFlags().BoolVar(&cli.noInput,
		"no-input", false, "Disable interactivity.")

	rootCmd.PersistentFlags().BoolVar(&cli.noColor,
		"no-color", false, "Disable colors.")

	rootCmd.PersistentFlags().BoolVar(&cli.agentMode,
		"agent-mode", false,
		"Output JSON, disable prompts and colors. Auto-enabled for AI agents; set AUTH0_AGENT_MODE=false to disable.")
}

func addSubCommands(rootCmd *cobra.Command, cli *cli) {
	// The order of the commands here matters.
	// Add new commands in a place that reflect its
	// relevance or relation with other commands.
	rootCmd.AddCommand(loginCmd(cli))
	rootCmd.AddCommand(logoutCmd(cli))
	rootCmd.AddCommand(tenantsCmd(cli))
	rootCmd.AddCommand(appsCmd(cli))
	rootCmd.AddCommand(agentsCmd(cli))
	rootCmd.AddCommand(aculCmd(cli))
	rootCmd.AddCommand(usersCmd(cli))
	rootCmd.AddCommand(rulesCmd(cli))
	rootCmd.AddCommand(actionsCmd(cli))
	rootCmd.AddCommand(apisCmd(cli))
	rootCmd.AddCommand(clientGrantsCmd(cli))
	rootCmd.AddCommand(rolesCmd(cli))
	rootCmd.AddCommand(organizationsCmd(cli))
	rootCmd.AddCommand(universalLoginCmd(cli))
	rootCmd.AddCommand(phoneCmd(cli))
	rootCmd.AddCommand(emailCmd(cli))
	rootCmd.AddCommand(customDomainsCmd(cli))
	rootCmd.AddCommand(quickstartsCmd(cli))
	rootCmd.AddCommand(attackProtectionCmd(cli))
	rootCmd.AddCommand(testCmd(cli))
	rootCmd.AddCommand(logsCmd(cli))
	rootCmd.AddCommand(apiCmd(cli))
	rootCmd.AddCommand(terraformCmd(cli))
	rootCmd.AddCommand(eventStreamsCmd(cli))
	rootCmd.AddCommand(formsCmd(cli))
	rootCmd.AddCommand(flowsCmd(cli))
	rootCmd.AddCommand(networkACLCmd(cli))
	rootCmd.AddCommand(connectionsCmd(cli))
	rootCmd.AddCommand(tenantSettingsCmd(cli))
	rootCmd.AddCommand(tokenExchangeCmd(cli))
	rootCmd.AddCommand(sessionsCmd(cli))
	rootCmd.AddCommand(refreshTokensCmd(cli))
	rootCmd.AddCommand(guardianCmd(cli))
	rootCmd.AddCommand(experimentationCmd(cli))
	rootCmd.AddCommand(universalPortalsCmd(cli))
	rootCmd.AddCommand(poppyCmd(cli))
	rootCmd.AddCommand(mcpCmd(cli))
	registerPluginCmd(rootCmd, cli, buildinfo.FeatureVersion())

	// The commands below are added after the installed plugins, so the plugins
	// are given them to find out which names a core command owns. The agent
	// command is deprecated in favor of the skills command.
	trailing := []*cobra.Command{docsCmd(cli), commandsCmd(cli), skillsCmd(cli), agentCmd(cli)}

	// Keep completion at the bottom.
	trailing = append(trailing, completionCmd(cli))

	registerPluginCommands(rootCmd, cli, buildinfo.FeatureVersion(), trailing)
	rootCmd.AddCommand(trailing...)
}

func contextWithCancel() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	guard := &interruptGuard{}

	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt)

	go handleInterrupts(ch, guard, cancel, os.Exit)

	return withInterruptGuard(ctx, guard)
}

// handleInterrupts reacts to Ctrl-C. The first one ends the process at once,
// unless a command that started other processes, such as a plugin, holds the
// guard: then the context ends, the command stops them, and Execute exits
// afterwards. A second interrupt does not wait for that.
func handleInterrupts(ch <-chan os.Signal, guard *interruptGuard, cancel func(), exit func(int)) {
	<-ch

	if guard.interrupt() {
		cancel()
		<-ch

		// The plugin is in a process group of its own, which this interrupt did not
		// reach, and it may be ignoring the request to stop that the first one made.
		runner.KillAll()
	}

	defer cancel()
	exit(exitInterrupted)
}

func overrideHelpAndVersionFlagText(cmd *cobra.Command) {
	cmd.Flags().BoolP("version", "v", false, "Version for auth0.")

	setHelpFlagTextFunc := func(c *cobra.Command) {
		c.Flags().BoolP("help", "h", false, fmt.Sprintf("Help for %s.", c.Name()))
	}

	setHelpFlagTextFunc(cmd)
	for _, c := range cmd.Commands() {
		setHelpFlagTextFunc(c)
		for _, c := range c.Commands() {
			setHelpFlagTextFunc(c)
		}
	}
}

func renderErrorMessage(display *display.Renderer, err error) {
	display.Heading(ansi.Red("error"))

	// The message ends with a command, so it gets no full stop.
	if _, ok := errors.AsType[pluginNotInstalledError](err); ok {
		display.Errorf("%s", err.Error())
		display.Newline()
		return
	}

	rawErrorMessage := []rune(err.Error())
	if len(rawErrorMessage) == 0 {
		display.Errorf("An unknown error occurred.")
		display.Newline()
		return
	}

	humanReadableErrorMessage := string(
		append(
			[]rune{unicode.ToUpper(rawErrorMessage[0])},
			rawErrorMessage[1:]...,
		),
	)
	if !strings.HasSuffix(humanReadableErrorMessage, ".") {
		humanReadableErrorMessage += "."
	}

	display.Errorf(humanReadableErrorMessage)

	// For a mistyped command, mirror Cobra's "did you mean" hint so a typo is
	// still guided to the right command even though we now reject it as an error
	// instead of printing help.
	var unknownCmd unknownCommandError
	if errors.As(err, &unknownCmd) && len(unknownCmd.suggestions) > 0 {
		display.Newline()
		display.Infof("Did you mean this?")
		for _, suggestion := range unknownCmd.suggestions {
			display.Detailf(suggestion)
		}
	}

	// Surface an `auth0 api` hint (kept out of the terse message) for interactive
	// users, mirroring the "did you mean" block above.
	var apiHint apiResponseHintError
	if errors.As(err, &apiHint) && apiHint.hint != "" {
		display.Newline()
		display.Infof(apiHint.hint)
	}

	display.Newline()
}

func trackCommandOutcome(cli *cli, executionErr error) {
	if cli.tracker == nil {
		return
	}

	// A plugin run sends the event of the plugin, and never the event of a command,
	// which carries the tenant and the output format.
	if cli.pluginRun != nil {
		trackPluginRun(cli, executionErr)
		return
	}

	installID := resolveInstallIDForTracking(cli)
	if installID == "" {
		return
	}

	if cli.executedCommandPath == "" {
		cli.executedCommandPath = "auth0"
	}

	properties := commandTrackingProperties(cli)

	if executionErr != nil {
		failureProperties := mergeProperties(properties, classifyCommandFailure(executionErr))
		cli.tracker.TrackCommandRun(cli.executedCommandPath, installID, failureProperties)
		return
	}

	successProperties := mergeProperties(properties, map[string]string{
		"success":      "true",
		"error_class":  "none",
		"error_reason": "none",
	})
	cli.tracker.TrackCommandRun(cli.executedCommandPath, installID, successProperties)
}

func commandTrackingProperties(cli *cli) map[string]string {
	return mergeProperties(contextTrackingProperties(cli), map[string]string{
		"no_input":      boolString(cli.noInput),
		"output_format": outputFormatForTracking(cli.renderer),
		"forced":        boolString(cli.force),
		"is_api":        boolString(isAPICommand(cli.executedCommandPath)),
		"tenant":        cli.tenant,
	})
}

// loginTrackingProperties attributes a login to its tenant, CI and agent context.
func loginTrackingProperties(cli *cli, domain string) map[string]string {
	return mergeProperties(contextTrackingProperties(cli), map[string]string{"tenant": domain})
}

// contextTrackingProperties reports how the CLI was invoked, shared by command-run and login events.
func contextTrackingProperties(cli *cli) map[string]string {
	return map[string]string{
		"interactive":  boolString(iostream.IsInputTerminal() && iostream.IsOutputTerminal()),
		"ci":           boolString(isCIEnvironment(os.Getenv)),
		"agent_client": cli.agentClientName(),
	}
}

// isAPICommand reports whether the executed command is the raw
// `auth0 api` Management API passthrough command.
func isAPICommand(commandPath string) bool {
	return commandPath == "auth0 api"
}

func outputFormatForTracking(renderer *display.Renderer) string {
	if renderer == nil || renderer.Format == "" {
		return "table"
	}

	return string(renderer.Format)
}

func isCIEnvironment(getEnv func(string) string) bool {
	for _, envVar := range ciEnvironmentVariables {
		rawValue := strings.TrimSpace(getEnv(envVar))
		if rawValue == "" {
			continue
		}

		lowerValue := strings.ToLower(rawValue)
		if lowerValue != "false" && lowerValue != "0" {
			return true
		}
	}

	return false
}

func boolString(value bool) string {
	if value {
		return "true"
	}

	return "false"
}

func mergeProperties(base map[string]string, override map[string]string) map[string]string {
	merged := make(map[string]string, len(base)+len(override))

	for k, v := range base {
		merged[k] = v
	}

	for k, v := range override {
		merged[k] = v
	}

	return merged
}

func resolveInstallIDForTracking(cli *cli) string {
	if cli.Config.InstallID != "" {
		return cli.Config.InstallID
	}

	// Env auth mode must not read the on-disk config, so report no install ID
	// rather than initializing from config.json.
	if envAuthEnabled(os.Getenv) {
		return ""
	}

	if err := cli.Config.Initialize(); err != nil {
		if errors.Is(err, config.ErrConfigFileMissing) {
			return ""
		}
		return ""
	}

	return cli.Config.InstallID
}

func classifyCommandFailure(err error) map[string]string {
	properties := map[string]string{
		"success":      "false",
		"error_class":  errorClass(err),
		"error_reason": errorReason(err),
	}

	return properties
}
