package cli

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/auth0/auth0-cli/internal/analytics"
)

const (
	feedbackMinMessageLength = 10
	feedbackMaxMessageLength = 1000
	// Heap truncates property values past 1024 characters, so the redacted
	// message (whose placeholders can be longer than what they replaced) is capped here.
	feedbackMaxPropertyLength = 1024

	// The schema version covers the Heap event's property set. Bump it when a
	// property is added, removed, or changes meaning, so Snowflake queries over the
	// Heap Connect table can tell old rows from new ones.
	feedbackSchemaVersion = "1"
)

// The structured fields are closed sets so the Heap (and downstream Snowflake)
// data groups cleanly without parsing free text. Only --message is free text.
var (
	// Kinds: what the feedback is about.
	feedbackKinds = []string{"bug", "confusing", "missing-feature", "docs", "praise", "other"}

	// Impacts: how badly the problem affected the task.
	feedbackImpacts = []string{"blocked", "workaround", "minor"}

	// Triggers: what prompted the feedback. "error" is set by the
	// ready-to-run hint in the JSON error envelope, which measures whether that
	// nudge works; "help" by the agent-mode help text; "skill" by the Auth0
	// agent skill's guidance; "manual" otherwise.
	feedbackTriggers = []string{"manual", "error", "help", "skill"}

	// Error codes mirror the coarse classes errorClass can return.
	feedbackErrorCodes = []string{"usage", "auth", "validation", "not_found", "conflict", "rate_limit", "api", "network", "unknown"}
)

// feedbackErrorReasonPattern bounds --error-reason. Reasons are a finer, growing
// set than codes, so they are shape-checked rather than matched to a list.
var feedbackErrorReasonPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

var (
	feedbackKind = Flag{
		Name:       "Kind",
		LongForm:   "kind",
		ShortForm:  "k",
		Help:       "Category of the feedback: " + strings.Join(feedbackKinds, ", ") + ".",
		IsRequired: true,
	}

	feedbackMessage = Flag{
		Name:      "Message",
		LongForm:  "message",
		ShortForm: "m",
		Help: fmt.Sprintf("What you were trying to do, what you expected, and what happened (%d-%d characters). "+
			"Do not include secrets, tokens, or personal data; common patterns are redacted before sending.",
			feedbackMinMessageLength, feedbackMaxMessageLength),
		IsRequired: true,
	}

	feedbackCommand = Flag{
		Name:      "Command",
		LongForm:  "command",
		ShortForm: "c",
		Help: "The CLI command the feedback is about, for example \"apps create\". " +
			"Only the command path is kept; arguments and flag values are dropped.",
	}

	feedbackErrorCode = Flag{
		Name:     "Error Code",
		LongForm: "error-code",
		Help: "The \"code\" from the JSON error envelope, if the feedback is about a failure: " +
			strings.Join(feedbackErrorCodes, ", ") + ".",
	}

	feedbackErrorReason = Flag{
		Name:     "Error Reason",
		LongForm: "error-reason",
		Help:     "The \"reason\" from the JSON error envelope, if present (for example \"missing_scopes\").",
	}

	feedbackImpact = Flag{
		Name:     "Impact",
		LongForm: "impact",
		Help:     "How much the problem affected your task: " + strings.Join(feedbackImpacts, ", ") + ".",
	}

	feedbackTrigger = Flag{
		Name:     "Trigger",
		LongForm: "trigger",
		Help:     "What prompted this feedback: " + strings.Join(feedbackTriggers, ", ") + ".",
	}

	feedbackDryRun = Flag{
		Name:     "Dry Run",
		LongForm: "dry-run",
		Help:     "Print exactly what would be sent, after redaction, without sending it.",
	}
)

type feedbackInputs struct {
	Kind        string
	Message     string
	Command     string
	ErrorCode   string
	ErrorReason string
	Impact      string
	Trigger     string
	DryRun      bool
}

// feedbackResult is the command's output: the payload as sent (post-redaction),
// so the agent can see exactly what left the machine.
type feedbackResult struct {
	Status        string         `json:"status"`
	ID            string         `json:"id"`
	SchemaVersion string         `json:"schema_version"`
	Tenant        string         `json:"tenant"`
	Kind          string         `json:"kind"`
	Impact        string         `json:"impact,omitempty"`
	Trigger       string         `json:"trigger"`
	Command       string         `json:"command,omitempty"`
	ErrorCode     string         `json:"error_code,omitempty"`
	ErrorReason   string         `json:"error_reason,omitempty"`
	Message       string         `json:"message"`
	Truncated     bool           `json:"truncated"`
	Redactions    map[string]int `json:"redactions"`
}

func (r *feedbackResult) AsTableHeader() []string { return nil }

func (r *feedbackResult) AsTableRow() []string { return nil }

func (r *feedbackResult) Object() interface{} { return r }

func (r *feedbackResult) KeyValues() [][]string {
	kvs := [][]string{
		{"STATUS", r.Status},
		{"ID", r.ID},
		{"TENANT", r.Tenant},
		{"KIND", r.Kind},
	}
	for _, kv := range [][]string{
		{"IMPACT", r.Impact},
		{"COMMAND", r.Command},
		{"ERROR CODE", r.ErrorCode},
		{"ERROR REASON", r.ErrorReason},
	} {
		if kv[1] != "" {
			kvs = append(kvs, kv)
		}
	}
	kvs = append(kvs,
		[]string{"MESSAGE", r.Message},
		[]string{"REDACTIONS", formatRedactionCounts(r.Redactions)},
	)
	return kvs
}

func feedbackCmd(cli *cli) *cobra.Command {
	var inputs feedbackInputs

	cmd := &cobra.Command{
		Use:   "feedback",
		Args:  cobra.NoArgs,
		Short: "Send feedback about the Auth0 CLI to the Auth0 team",
		Long: "Send structured feedback about the Auth0 CLI to the Auth0 team.\n\n" +
			"Built for AI agents as well as people: if a command failed unexpectedly, its output " +
			"was confusing, a capability you needed was missing, or the docs misled you, say so here.\n\n" +
			"Never include secrets, tokens, passwords, or personal data. Before anything is sent, the CLI " +
			"redacts common patterns (emails, JWTs, bearer tokens, API keys, client secrets, IP addresses, " +
			"phone numbers, card numbers, home-directory paths and URL query strings) and reports what it removed. " +
			"Use '--dry-run' to see the exact payload without sending it.\n\n" +
			"Requires an authenticated tenant (run 'auth0 login' first). Feedback is attributed to that tenant " +
			"so the Auth0 team can follow up; anonymous feedback is not accepted.\n\n" +
			"Feedback is sent through the CLI's usage analytics and respects the same opt-out: " +
			"it is disabled when AUTH0_CLI_ANALYTICS=false.",
		Example: `  auth0 feedback --kind bug --impact blocked --command "apps create" --error-code validation \
    --message "apps create --data rejected a valid callbacks array; expected it to accept a list of URLs"
  auth0 feedback -k missing-feature -m "No way to list which tenant a client ID belongs to"
  auth0 feedback -k confusing -c "logs tail" -m "Unclear whether --filter uses Lucene syntax" --dry-run
  auth0 feedback -k praise -m "The --schema flag made building --data payloads easy" --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runFeedback(cmd.Context(), cli, cmd.Root(), inputs)
		},
	}

	feedbackKind.RegisterString(cmd, &inputs.Kind, "")
	feedbackMessage.RegisterString(cmd, &inputs.Message, "")
	feedbackCommand.RegisterString(cmd, &inputs.Command, "")
	feedbackErrorCode.RegisterString(cmd, &inputs.ErrorCode, "")
	feedbackErrorReason.RegisterString(cmd, &inputs.ErrorReason, "")
	feedbackImpact.RegisterString(cmd, &inputs.Impact, "")
	feedbackTrigger.RegisterString(cmd, &inputs.Trigger, "manual")
	feedbackDryRun.RegisterBool(cmd, &inputs.DryRun, false)

	cmd.Flags().BoolVar(&cli.json, "json", false, "Output in json format.")
	cmd.Flags().BoolVar(&cli.jsonCompact, "json-compact", false, "Output in compact json format.")
	cmd.MarkFlagsMutuallyExclusive("json", "json-compact")

	return cmd
}

func runFeedback(ctx context.Context, cli *cli, root *cobra.Command, inputs feedbackInputs) error {
	// The command sits behind the root auth gate; this guard keeps feedback from
	// ever being built, previewed or sent without an authenticated tenant.
	if strings.TrimSpace(cli.tenant) == "" {
		return authError{
			err:    errors.New("feedback requires an authenticated tenant: run 'auth0 login' first"),
			reason: "not_logged_in",
		}
	}

	result, err := buildFeedback(root, inputs)
	if err != nil {
		return err
	}
	result.Tenant = cli.tenant

	if inputs.DryRun {
		result.Status = "dry_run"
		cli.renderer.Result(result)
		return nil
	}

	if !analytics.ShouldTrack() {
		return usageError{
			err:    errors.New("feedback is disabled because analytics is off (AUTH0_CLI_ANALYTICS=false) or this is a development build"),
			reason: "feedback_disabled",
		}
	}

	if err := cli.tracker.SubmitFeedback(ctx, feedbackIdentity(cli), feedbackProperties(cli, result)); err != nil {
		return err
	}

	result.Status = "submitted"
	cli.renderer.Successf("Thanks! Your feedback was sent to the Auth0 team.")
	if len(result.Redactions) > 0 {
		cli.renderer.Warnf("Redacted before sending: %s", formatRedactionCounts(result.Redactions))
	}
	cli.renderer.Result(result)

	return nil
}

// buildFeedback validates the inputs and produces the redacted payload. It does
// no I/O, so everything that decides what leaves the machine is unit-testable.
func buildFeedback(root *cobra.Command, inputs feedbackInputs) (*feedbackResult, error) {
	kind := strings.ToLower(strings.TrimSpace(inputs.Kind))
	if !slices.Contains(feedbackKinds, kind) {
		return nil, feedbackUsageError("invalid_kind",
			fmt.Sprintf("invalid --kind %q: must be one of %s", inputs.Kind, strings.Join(feedbackKinds, ", ")))
	}

	message := strings.TrimSpace(inputs.Message)
	if n := utf8.RuneCountInString(message); n < feedbackMinMessageLength || n > feedbackMaxMessageLength {
		return nil, feedbackUsageError("invalid_message",
			fmt.Sprintf("--message must be %d-%d characters (got %d): say what you tried, what you expected, and what happened",
				feedbackMinMessageLength, feedbackMaxMessageLength, n))
	}

	command, err := canonicalFeedbackCommand(root, inputs.Command)
	if err != nil {
		return nil, err
	}

	impact, err := optionalEnum("impact", inputs.Impact, feedbackImpacts)
	if err != nil {
		return nil, err
	}

	trigger, err := optionalEnum("trigger", inputs.Trigger, feedbackTriggers)
	if err != nil {
		return nil, err
	}
	if trigger == "" {
		trigger = "manual"
	}

	errorCode, err := optionalEnum("error-code", inputs.ErrorCode, feedbackErrorCodes)
	if err != nil {
		return nil, err
	}

	errorReason := strings.ToLower(strings.TrimSpace(inputs.ErrorReason))
	if errorReason != "" && !feedbackErrorReasonPattern.MatchString(errorReason) {
		return nil, feedbackUsageError("invalid_error_reason",
			fmt.Sprintf("invalid --error-reason %q: pass the lower-case \"reason\" from the JSON error envelope, for example \"missing_scopes\"", inputs.ErrorReason))
	}

	redacted, counts := redactFeedback(message)
	truncated := utf8.RuneCountInString(redacted) > feedbackMaxPropertyLength

	return &feedbackResult{
		ID:            uuid.NewString(),
		SchemaVersion: feedbackSchemaVersion,
		Kind:          kind,
		Impact:        impact,
		Trigger:       trigger,
		Command:       command,
		ErrorCode:     errorCode,
		ErrorReason:   errorReason,
		Message:       truncateRunes(redacted, feedbackMaxPropertyLength),
		Truncated:     truncated,
		Redactions:    counts,
	}, nil
}

// canonicalFeedbackCommand resolves a user-supplied command to its canonical path
// in the command tree. Only the path is kept: positional arguments and flags may
// carry IDs, emails or secrets, so they are dropped rather than sent.
func canonicalFeedbackCommand(root *cobra.Command, raw string) (string, error) {
	var tokens []string
	for _, token := range strings.Fields(raw) {
		if strings.HasPrefix(token, "-") {
			break
		}
		tokens = append(tokens, token)
	}
	if len(tokens) > 0 && tokens[0] == root.Name() {
		tokens = tokens[1:]
	}
	if len(tokens) == 0 {
		return "", nil
	}

	found, _, err := root.Find(tokens)
	if err != nil || found == nil || found == root {
		return "", feedbackUsageError("unknown_command",
			fmt.Sprintf("unknown --command %q: pass a CLI command path such as \"apps create\"; run 'auth0 commands --flat' to list them", raw))
	}

	return found.CommandPath(), nil
}

// feedbackProperties builds the Heap event properties. The tenant and invocation
// context (agent client, CI, interactivity) use the same keys as command-run
// events, so feedback joins to usage and to the customer that owns the tenant.
//
// Every property is always present (absent values are "none") and, apart from
// feedback_message, drawn from a closed or shape-checked set, so the Heap Connect
// columns in Snowflake are dense and groupable. Counts are decimal strings
// because Heap server-side properties are strings.
func feedbackProperties(cli *cli, result *feedbackResult) map[string]string {
	redactionTotal := 0
	for _, n := range result.Redactions {
		redactionTotal += n
	}

	return mergeProperties(contextTrackingProperties(cli), map[string]string{
		"tenant":                   result.Tenant,
		"feedback_schema_version":  result.SchemaVersion,
		"feedback_id":              result.ID,
		"feedback_kind":            result.Kind,
		"feedback_impact":          valueOrNone(result.Impact),
		"feedback_trigger":         result.Trigger,
		"feedback_command":         valueOrNone(result.Command),
		"feedback_error_code":      valueOrNone(result.ErrorCode),
		"feedback_error_reason":    valueOrNone(result.ErrorReason),
		"feedback_message":         result.Message,
		"feedback_message_length":  strconv.Itoa(utf8.RuneCountInString(result.Message)),
		"feedback_truncated":       boolString(result.Truncated),
		"feedback_redacted":        boolString(redactionTotal > 0),
		"feedback_redaction_count": strconv.Itoa(redactionTotal),
		"feedback_redactions":      formatRedactionCounts(result.Redactions),
	})
}

// feedbackIdentity reuses the install ID that command-run events use. Env auth
// mode has no install ID (it never reads the config file), so it falls back to
// the authenticated tenant; feedback is never sent without one.
func feedbackIdentity(cli *cli) string {
	if id := resolveInstallIDForTracking(cli); id != "" {
		return id
	}
	return "tenant:" + cli.tenant
}

// feedbackHintFor returns a ready-to-run 'auth0 feedback' command for the JSON
// error envelope, so an agent that hits a failure knows it can report it. It is
// empty when feedback could not be sent or would not help.
func feedbackHintFor(commandPath string, err error) string {
	if err == nil || !analytics.ShouldTrack() || errors.Is(err, context.Canceled) {
		return ""
	}
	if strings.HasPrefix(commandPath, "auth0 feedback") {
		return ""
	}
	// Feedback requires a valid login, so don't suggest it for failures that mean
	// there isn't one; it would fail the same way. A 403 ("forbidden") comes from
	// the API with a valid token, so it still gets the hint.
	if errorClass(err) == "auth" && errorReason(err) != "forbidden" {
		return ""
	}

	hint := "auth0 feedback --kind bug --trigger error"
	if commandPath != "" && commandPath != "auth0" {
		hint += fmt.Sprintf(" --command %q", strings.TrimPrefix(commandPath, "auth0 "))
	}
	if code := errorClass(err); slices.Contains(feedbackErrorCodes, code) {
		hint += " --error-code " + code
	}
	if reason := errorReason(err); reason != "" && reason != "none" && feedbackErrorReasonPattern.MatchString(reason) {
		hint += " --error-reason " + reason
	}

	return hint + ` --message "<what you tried, what you expected, what happened; no secrets or personal data>"`
}

// optionalEnum normalizes an optional flag value and checks it against allowed.
func optionalEnum(flag, raw string, allowed []string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" || slices.Contains(allowed, value) {
		return value, nil
	}
	return "", feedbackUsageError("invalid_"+strings.ReplaceAll(flag, "-", "_"),
		fmt.Sprintf("invalid --%s %q: must be one of %s", flag, raw, strings.Join(allowed, ", ")))
}

func feedbackUsageError(reason, message string) error {
	return usageError{err: errors.New(message), reason: reason}
}

func valueOrNone(value string) string {
	if value == "" {
		return "none"
	}
	return value
}

func truncateRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit])
}
