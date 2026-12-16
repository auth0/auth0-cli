package cli

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"
	"unicode"

	"github.com/auth0/go-auth0/management"
	managementv3 "github.com/auth0/go-auth0/v3/management"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v2"

	"github.com/auth0/auth0-cli/internal/ansi"
	"github.com/auth0/auth0-cli/internal/auth0"
	"github.com/auth0/auth0-cli/internal/display"
	"github.com/auth0/auth0-cli/internal/prompt"
)

// mcpSampleConfig is the sample config written by 'auth0 mcp init --sample'.
//
//go:embed data/mcp-delegation-sample.yaml
var mcpSampleConfig string

const (
	mcpOBOProfileType = "on_behalf_of_token_exchange"
	mcpTokenDialect   = "rfc9068_profile_authz"
	mcpGrantPolicy    = "require_client_grant"

	mcpActionCreate    = "create"
	mcpActionUpdate    = "update"
	mcpActionUnchanged = "unchanged"
)

var (
	mcpConfigPath = Flag{
		Name:      "Config",
		LongForm:  "config",
		ShortForm: "c",
		Help:      "Path to the YAML file that declares the MCP servers, downstream APIs and tool-to-API mappings. With --sample, the file to write (default auth0-mcp.yaml).",
	}
	mcpSample = Flag{
		Name:     "Sample",
		LongForm: "sample",
		Help:     "Write a commented sample config file to edit, then exit. Needs no login.",
	}
	mcpRoles = Flag{
		Name:     "Roles",
		LongForm: "role",
		Help:     "ID of a role to check for the permissions users need on the MCP servers and downstream APIs. Repeat or comma-separate for more roles.",
	}
	mcpDryRun = Flag{
		Name:     "Dry Run",
		LongForm: "dry-run",
		Help:     "Show the plan without changing the tenant.",
	}
)

// errMCPConfigRequired is returned when --config is missing.
var errMCPConfigRequired = usageError{
	err:    errors.New("a config file is required: pass --config auth0-mcp.yaml (run 'auth0 mcp init --sample' to create one)"),
	reason: "missing_required_flags",
}

const mcpOBOPrerequisite = `On-Behalf-Of Token Exchange is on by default. If your server's token exchanges fail with "Profile not enabled for tenant", ask Auth0 to enable it for your tenant.`

// mcpAllowAllScopesDetail describes the grant of a server whose tools declare no scopes.
const mcpAllowAllScopesDetail = "user-delegated, all scopes (allow_all_scopes) until a tool declares a scope"

// errMCPInitNeedsForce is returned when init cannot ask for confirmation.
var errMCPInitNeedsForce = errors.New("cannot ask for confirmation: review the plan, then re-run with --force to apply it")

// mcpConfig is the delegation graph declared in auth0-mcp.yaml.
type mcpConfig struct {
	Tenant         mcpTenantConfig                   `yaml:"tenant"`
	MCPServers     map[string]mcpServerConfig        `yaml:"mcp_servers"`
	DownstreamAPIs map[string]mcpDownstreamAPIConfig `yaml:"downstream_apis"`
}

type mcpTenantConfig struct {
	DomainConnections []string `yaml:"domain_connections"`
}

type mcpServerConfig struct {
	Name         string                   `yaml:"name"`
	Audience     string                   `yaml:"audience"`
	Organization string                   `yaml:"organization"`
	Tools        map[string]mcpToolConfig `yaml:"tools"`
}

type mcpToolConfig struct {
	MCPCapabilities []string                   `yaml:"mcp_capabilities"`
	Targets         map[string]mcpTargetConfig `yaml:"targets"`
}

type mcpTargetConfig struct {
	APICapabilities []string `yaml:"api_capabilities"`
}

type mcpDownstreamAPIConfig struct {
	Name     string `yaml:"name"`
	Audience string `yaml:"audience"`
}

// scopeUsage maps each scope to the tools or MCP servers that need it, so the
// plan and the scope descriptions can say why a scope exists.
type scopeUsage map[string][]string

func (u scopeUsage) add(scope, user string) {
	if !slices.Contains(u[scope], user) {
		u[scope] = append(u[scope], user)
	}
}

func (u scopeUsage) scopes() []string {
	return slices.Sorted(maps.Keys(u))
}

// scopeList names the scopes for a plan detail, or says there are none.
func scopeList(scopes []string) string {
	if len(scopes) == 0 {
		return "no scopes"
	}
	return "scopes " + strings.Join(scopes, ", ")
}

func (s mcpServerConfig) displayName(key string) string {
	if s.Name != "" {
		return s.Name
	}
	return key
}

func (a mcpDownstreamAPIConfig) displayName(key string) string {
	if a.Name != "" {
		return a.Name
	}
	return key
}

func loadMCPConfig(path string) (*mcpConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", path, err)
	}

	var cfg mcpConfig
	if err := yaml.UnmarshalStrict(data, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", path, err)
	}

	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("invalid %s:\n%w", path, err)
	}

	return &cfg, nil
}

func (c *mcpConfig) validate() error {
	var errs []error
	audiences := map[string]string{}

	checkAudience := func(owner, audience string, requireURL bool) {
		switch {
		case audience == "":
			errs = append(errs, fmt.Errorf("%s: audience is required", owner))
			return
		case strings.TrimSpace(audience) != audience:
			errs = append(errs, fmt.Errorf("%s: audience %q has leading or trailing whitespace", owner, audience))
			return
		}
		if requireURL {
			if u, err := url.Parse(audience); err != nil || u.Scheme == "" || u.Host == "" {
				errs = append(errs, fmt.Errorf("%s: audience %q must be an absolute URL (the MCP resource identifier)", owner, audience))
			}
		}
		if other, ok := audiences[audience]; ok {
			errs = append(errs, fmt.Errorf("%s: audience %q is already used by %s; every MCP server and API needs its own audience", owner, audience, other))
		}
		audiences[audience] = owner
	}

	// A space separates scopes in a token, so a scope value containing one would corrupt the scope claim.
	checkScopes := func(owner string, scopes []string) {
		for _, scope := range scopes {
			if scope == "" || strings.ContainsFunc(scope, unicode.IsSpace) {
				errs = append(errs, fmt.Errorf("%s: scope %q must be non-empty and contain no spaces; list each scope separately", owner, scope))
			}
		}
	}

	if len(c.MCPServers) == 0 {
		errs = append(errs, errors.New("mcp_servers: declare at least one MCP server"))
	}

	for _, key := range slices.Sorted(maps.Keys(c.DownstreamAPIs)) {
		checkAudience("downstream_apis."+key, c.DownstreamAPIs[key].Audience, false)
	}

	for _, key := range slices.Sorted(maps.Keys(c.MCPServers)) {
		server := c.MCPServers[key]
		owner := "mcp_servers." + key
		checkAudience(owner, server.Audience, true)

		if !slices.Contains([]string{"required", "optional", "disabled"}, server.Organization) {
			errs = append(errs, fmt.Errorf("%s: organization must be one of required, optional or disabled", owner))
		}
		if len(server.Tools) == 0 {
			errs = append(errs, fmt.Errorf("%s: declare at least one tool", owner))
		}

		for _, toolKey := range slices.Sorted(maps.Keys(server.Tools)) {
			tool := server.Tools[toolKey]
			toolOwner := owner + ".tools." + toolKey
			// Both mcp_capabilities and targets are optional: a tool without scopes needs only a signed-in user.
			checkScopes(toolOwner+".mcp_capabilities", tool.MCPCapabilities)
			for _, targetKey := range slices.Sorted(maps.Keys(tool.Targets)) {
				targetOwner := toolOwner + ".targets." + targetKey
				if _, ok := c.DownstreamAPIs[targetKey]; !ok {
					errs = append(errs, fmt.Errorf("%s: not declared under downstream_apis", targetOwner))
				}
				if len(tool.Targets[targetKey].APICapabilities) == 0 {
					errs = append(errs, fmt.Errorf("%s: set api_capabilities", targetOwner))
				}
				checkScopes(targetOwner+".api_capabilities", tool.Targets[targetKey].APICapabilities)
			}
		}
	}

	for _, name := range c.Tenant.DomainConnections {
		if strings.TrimSpace(name) == "" {
			errs = append(errs, errors.New("tenant.domain_connections: connection names cannot be empty"))
		}
	}

	return errors.Join(errs...)
}

// mcpServerScopes returns the scopes the MCP server's API must define.
func (c *mcpConfig) mcpServerScopes(serverKey string) scopeUsage {
	usage := scopeUsage{}
	for toolKey, tool := range c.MCPServers[serverKey].Tools {
		for _, scope := range tool.MCPCapabilities {
			usage.add(scope, toolKey)
		}
	}
	return usage
}

// downstreamAPIScopes returns the scopes a downstream API must define, across all MCP servers.
func (c *mcpConfig) downstreamAPIScopes(apiKey string) scopeUsage {
	usage := scopeUsage{}
	for serverKey, server := range c.MCPServers {
		for scope := range c.delegatedScopes(serverKey, apiKey) {
			usage.add(scope, server.displayName(serverKey))
		}
	}
	return usage
}

// delegatedScopes returns the scopes one MCP server may obtain on one downstream API.
func (c *mcpConfig) delegatedScopes(serverKey, apiKey string) scopeUsage {
	usage := scopeUsage{}
	for toolKey, tool := range c.MCPServers[serverKey].Tools {
		for _, scope := range tool.Targets[apiKey].APICapabilities {
			usage.add(scope, toolKey)
		}
	}
	return usage
}

// mcpChange is one step of the plan. Unchanged steps are kept so the plan shows the whole graph.
type mcpChange struct {
	Action  string   `json:"action"`
	Kind    string   `json:"kind"`
	Name    string   `json:"name"`
	Details []string `json:"details,omitempty"`
	// Issues are problems this command does not fix, such as on existing downstream APIs; verify fails on them.
	Issues []string `json:"issues,omitempty"`

	apply func(context.Context) error
}

type mcpServerResult struct {
	Name         string            `json:"name"`
	Audience     string            `json:"audience"`
	Organization string            `json:"organization"`
	ClientID     string            `json:"client_id,omitempty"`
	Targets      []mcpTargetResult `json:"targets,omitempty"`
}

type mcpTargetResult struct {
	Name     string   `json:"name"`
	Audience string   `json:"audience"`
	Scopes   []string `json:"scopes"`
}

type mcpPlan struct {
	Changes  []*mcpChange       `json:"changes"`
	Warnings []string           `json:"warnings,omitempty"`
	Servers  []*mcpServerResult `json:"mcp_servers"`
	// RolePermissions lists, per API, the permissions users' roles must grant (RBAC is on).
	RolePermissions []mcpTargetResult `json:"role_permissions"`
	Applied         bool              `json:"applied"`
	// Unconfirmed lists the steps that still differ from the config when the tenant is re-read after apply.
	Unconfirmed []string `json:"unconfirmed,omitempty"`
}

func (p *mcpPlan) add(change *mcpChange) {
	p.Changes = append(p.Changes, change)
}

// pendingSteps names the steps that would still create or update something.
func (p *mcpPlan) pendingSteps() []string {
	var steps []string
	for _, change := range p.Changes {
		if change.Action != mcpActionUnchanged {
			steps = append(steps, change.Kind+" "+change.Name)
		}
	}
	return steps
}

// issuesError fails init when steps keep problems it reports but does not fix, as verify does.
func (p *mcpPlan) issuesError(configPath string) error {
	var steps []string
	for _, change := range p.Changes {
		if len(change.Issues) > 0 {
			steps = append(steps, change.Kind+" "+change.Name)
		}
	}
	if len(steps) == 0 {
		return nil
	}
	return fmt.Errorf("%d step(s) have problems init does not fix: %s. Fix them, then run 'auth0 mcp verify --config %s'",
		len(steps), strings.Join(steps, ", "), configPath)
}

func (p *mcpPlan) pending() int {
	count := 0
	for _, change := range p.Changes {
		if change.Action != mcpActionUnchanged {
			count++
		}
	}
	return count
}

func mcpCmd(cli *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Configure Auth0 for MCP servers",
		Long:  "Configure an Auth0 tenant to secure MCP servers and let their tools call your APIs on the user's behalf.",
	}

	cmd.SetUsageTemplate(resourceUsageTemplate())
	cmd.AddCommand(mcpInitCmd(cli))
	cmd.AddCommand(mcpVerifyCmd(cli))

	return cmd
}

func mcpInitCmd(cli *cli) *cobra.Command {
	var inputs struct {
		ConfigPath string
		DryRun     bool
		Sample     bool
	}

	cmd := &cobra.Command{
		Use:   "init",
		Args:  cobra.NoArgs,
		Short: "Create or reconcile the Auth0 resources for MCP servers",
		Long: "Create or reconcile everything an MCP server needs to sign users in and call your APIs on their behalf.\n\n" +
			"Reads the delegation graph from a YAML file, shows the plan, and applies it after confirmation. " +
			"It enables the required tenant settings, creates or updates the MCP server and downstream APIs and their scopes, " +
			"creates one confidential On-Behalf-Of client per MCP server, and grants it the declared scopes on each downstream API. " +
			"The default grant for third-party clients gives every third-party client in the tenant access to the MCP scopes.\n\n" +
			"It never creates Organizations, adds members, or changes role assignments. Re-running it is safe: " +
			"existing resources are only updated where they differ, and existing scopes are never removed.\n\n" +
			mcpOBOPrerequisite + "\n\n" +
			"Without a terminal to confirm in, pass --force to apply. Use --sample to write a commented sample config file to start from.\n\n" +
			"init exits non-zero when problems it does not fix remain, such as an existing API that blocks the On-Behalf-Of exchange.\n\n" +
			"If no tool on an MCP server declares a scope, its third-party grant uses allow_all_scopes, because Auth0 rejects a grant without scopes. " +
			"Until a tool declares a scope, any scope added to that API, including in the Dashboard, goes to every third-party client; " +
			"re-running init then switches the grant to the declared scopes.",
		Example: `  auth0 mcp init --sample
  auth0 mcp init --config auth0-mcp.yaml --dry-run
  auth0 mcp init --config auth0-mcp.yaml
  auth0 mcp init -c auth0-mcp.yaml --force --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if inputs.Sample {
				return writeMCPSampleConfig(cmd, cli, inputs.ConfigPath)
			}
			if inputs.ConfigPath == "" {
				return errMCPConfigRequired
			}

			cfg, err := loadMCPConfig(inputs.ConfigPath)
			if err != nil {
				return err
			}

			var plan *mcpPlan
			if err := ansi.Waiting(func() (err error) {
				plan, err = buildMCPPlan(cmd.Context(), cli, cfg)
				return err
			}); err != nil {
				return err
			}

			if inputs.DryRun {
				renderMCPPlan(cli, plan)
				return nil
			}
			if plan.pending() == 0 {
				renderMCPPlan(cli, plan)
				return plan.issuesError(inputs.ConfigPath)
			}

			if !cli.json && !cli.jsonCompact {
				renderMCPPlan(cli, plan)
			}

			// The plan changes tenant-wide settings and grants, so it is never applied unconfirmed.
			if !cli.force {
				if cli.agentMode || !canPrompt(cmd) {
					if cli.json || cli.jsonCompact {
						renderMCPPlan(cli, plan) // JSON mode prints nothing before this, so the plan to review goes to stdout.
					}
					return errMCPInitNeedsForce
				}
				if cli.json || cli.jsonCompact {
					// The JSON plan prints only after apply, so name the changes being confirmed (on stderr).
					cli.renderer.Infof("Changes to apply: %s", strings.Join(plan.pendingSteps(), "; "))
				}
				if confirmed := prompt.Confirm(fmt.Sprintf("Apply %d change(s) to tenant %s?", plan.pending(), cli.tenant)); !confirmed {
					return nil
				}
			}

			if err := ansi.Spinner("Applying MCP delegation plan", func() error {
				if err := applyMCPPlan(cmd.Context(), plan); err != nil {
					return err
				}

				// Re-read the tenant to confirm every step took effect.
				check, err := buildMCPPlan(cmd.Context(), cli, cfg)
				if err != nil {
					return fmt.Errorf("changes were applied, but re-reading the tenant to confirm them failed: %w", err)
				}
				plan.Unconfirmed = check.pendingSteps()
				return nil
			}); err != nil {
				return err
			}

			plan.Applied = true
			renderMCPResult(cli, plan)
			if len(plan.Unconfirmed) > 0 {
				return fmt.Errorf("%d step(s) still differ from the config after apply: %s. Run 'auth0 mcp verify --config %s' to see what differs",
					len(plan.Unconfirmed), strings.Join(plan.Unconfirmed, ", "), inputs.ConfigPath)
			}
			return plan.issuesError(inputs.ConfigPath)
		},
	}

	mcpConfigPath.RegisterString(cmd, &inputs.ConfigPath, "")
	mcpDryRun.RegisterBool(cmd, &inputs.DryRun, false)
	mcpSample.RegisterBool(cmd, &inputs.Sample, false)
	cmd.Flags().BoolVar(&cli.force, "force", false, "Skip confirmation. With --sample, replace an existing file.")
	cmd.Flags().BoolVar(&cli.json, "json", false, "Output in json format.")
	cmd.Flags().BoolVar(&cli.jsonCompact, "json-compact", false, "Output in compact json format.")
	cmd.MarkFlagsMutuallyExclusive("json", "json-compact")

	return cmd
}

// mcpSampleRequested reports whether --sample was passed, which only writes a local file and needs no login.
func mcpSampleRequested(cmd *cobra.Command) bool {
	f := cmd.Flags().Lookup(mcpSample.LongForm)
	return cmd.CommandPath() == "auth0 mcp init" && f != nil && f.Value.String() == "true"
}

// writeMCPSampleConfig writes the sample config, asking before it replaces an existing file.
func writeMCPSampleConfig(cmd *cobra.Command, cli *cli, path string) error {
	if path == "" {
		path = "auth0-mcp.yaml"
	}

	if _, err := os.Stat(path); err == nil && !cli.force {
		if !canPrompt(cmd) {
			return fmt.Errorf("%s already exists: pass --force to replace it, or --config to choose another path", path)
		}
		if !prompt.Confirm(fmt.Sprintf("Replace the existing file %s?", path)) {
			return nil
		}
	}

	if err := os.WriteFile(path, []byte(mcpSampleConfig), 0644); err != nil {
		return fmt.Errorf("failed to write %s: %w", path, err)
	}

	if cli.json || cli.jsonCompact {
		renderMCPJSON(cli, struct {
			Path string `json:"path"`
		}{path})
		return nil
	}
	cli.renderer.Successf("Sample config written to %s.", ansi.Green(path))
	cli.renderer.Output(fmt.Sprintf("\nNext steps:\n"+
		"  1. Configure it for your MCP server: set its audience (the URL it is served from), its tools\n"+
		"     and their scopes, and the APIs each tool calls on the user's behalf.\n"+
		"  2. Preview the changes to your tenant:  %s\n"+
		"  3. Apply them:                          %s\n",
		ansi.Cyan("auth0 mcp init --config "+path+" --dry-run"), ansi.Cyan("auth0 mcp init --config "+path)))
	return nil
}

// applyMCPPlan applies the steps in order and stops at the first failure. Steps that
// depend on a failed one are never attempted, and the error says what was applied.
func applyMCPPlan(ctx context.Context, plan *mcpPlan) error {
	applied := 0
	for i, change := range plan.Changes {
		if change.apply == nil {
			continue
		}
		if err := change.apply(ctx); err != nil {
			var skipped []string
			for _, next := range plan.Changes[i+1:] {
				if next.apply != nil {
					skipped = append(skipped, next.Kind+" "+next.Name)
				}
			}
			summary := fmt.Sprintf("applied %d of %d change(s) before this failure", applied, plan.pending())
			if len(skipped) > 0 {
				summary += "; not attempted: " + strings.Join(skipped, ", ")
			}
			if change.Kind == "OBO client" {
				summary += ". If On-Behalf-Of Token Exchange is not enabled for this tenant, ask Auth0 to enable it"
			}
			return fmt.Errorf("failed to %s %s %q: %w\n%s. Fix the cause and re-run: applied steps show as unchanged", change.Action, change.Kind, change.Name, err, summary)
		}
		applied++
	}
	return nil
}

// mcpCheck is one result of 'auth0 mcp verify'.
type mcpCheck struct {
	Kind    string   `json:"kind"`
	Name    string   `json:"name"`
	Passed  bool     `json:"passed"`
	Details []string `json:"details,omitempty"`

	fixedByInit bool // The init command would create or update it.
	manualFix   bool // Has problems init does not fix.
}

type mcpVerifyResult struct {
	Checks   []mcpCheck `json:"checks"`
	Warnings []string   `json:"warnings,omitempty"`
}

// check passes when init would change nothing and the step has no issues it leaves unfixed.
func (c *mcpChange) check() mcpCheck {
	check := mcpCheck{
		Kind:        c.Kind,
		Name:        c.Name,
		Passed:      c.Action == mcpActionUnchanged && len(c.Issues) == 0,
		fixedByInit: c.Action != mcpActionUnchanged,
		manualFix:   len(c.Issues) > 0,
	}
	if c.Action != mcpActionUnchanged {
		check.Details = append([]string{"auth0 mcp init would " + c.Action + " it"}, c.Details...)
	}
	check.Details = append(check.Details, c.Issues...)
	return check
}

func (r *mcpVerifyResult) failed() int {
	count := 0
	for _, check := range r.Checks {
		if !check.Passed {
			count++
		}
	}
	return count
}

func mcpVerifyCmd(cli *cli) *cobra.Command {
	var inputs struct {
		ConfigPath string
		Roles      []string
	}

	cmd := &cobra.Command{
		Use:   "verify",
		Args:  cobra.NoArgs,
		Short: "Check that the tenant matches an MCP config",
		Long: "Check, without changing anything, that the tenant has everything 'auth0 mcp init' configures for the given config.\n\n" +
			"A step passes when it already matches the config, and fails when 'auth0 mcp init' would still create or update it. " +
			"With --role, it also checks that each role grants the permissions users need on the MCP servers and downstream APIs.\n\n" +
			"Exits with an error when any check fails.",
		Example: `  auth0 mcp verify --config auth0-mcp.yaml
  auth0 mcp verify -c auth0-mcp.yaml --role rol_123
  auth0 mcp verify -c auth0-mcp.yaml --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if inputs.ConfigPath == "" {
				return errMCPConfigRequired
			}

			cfg, err := loadMCPConfig(inputs.ConfigPath)
			if err != nil {
				return err
			}

			var result *mcpVerifyResult
			if err := ansi.Waiting(func() (err error) {
				result, err = verifyMCPConfig(cmd.Context(), cli, cfg, inputs.Roles)
				return err
			}); err != nil {
				return err
			}

			renderMCPVerify(cli, result, inputs.ConfigPath)
			if failed := result.failed(); failed > 0 {
				return fmt.Errorf("%d of %d check(s) failed", failed, len(result.Checks))
			}
			return nil
		},
	}

	mcpConfigPath.RegisterString(cmd, &inputs.ConfigPath, "")
	mcpRoles.RegisterStringSlice(cmd, &inputs.Roles, nil)
	cmd.Flags().BoolVar(&cli.json, "json", false, "Output in json format.")
	cmd.Flags().BoolVar(&cli.jsonCompact, "json-compact", false, "Output in compact json format.")
	cmd.MarkFlagsMutuallyExclusive("json", "json-compact")

	return cmd
}

// verifyMCPConfig turns the plan into pass/fail checks, then checks each role's permissions.
func verifyMCPConfig(ctx context.Context, cli *cli, cfg *mcpConfig, roleIDs []string) (*mcpVerifyResult, error) {
	plan, err := buildMCPPlan(ctx, cli, cfg)
	if err != nil {
		return nil, err
	}

	result := &mcpVerifyResult{Warnings: plan.Warnings}
	for _, change := range plan.Changes {
		result.Checks = append(result.Checks, change.check())
	}

	for _, roleID := range roleIDs {
		result.Checks = append(result.Checks, checkMCPRole(ctx, cli, roleID, plan.RolePermissions))
	}

	return result, nil
}

// checkMCPRole reports, per API, the required permissions the role does not grant.
// A role that cannot be read fails its check, so the rest of the report still prints.
func checkMCPRole(ctx context.Context, cli *cli, roleID string, required []mcpTargetResult) mcpCheck {
	granted := map[string]bool{}
	for page := 0; ; page++ {
		list, err := cli.api.Role.Permissions(ctx, roleID, management.Page(page), management.PerPage(100))
		if err != nil {
			return mcpCheck{Kind: "role", Name: roleID, Details: []string{"failed to read the role's permissions: " + err.Error()}}
		}
		for _, permission := range list.Permissions {
			granted[permission.GetResourceServerIdentifier()+" "+permission.GetName()] = true
		}
		if !list.HasNext() {
			break
		}
	}

	check := mcpCheck{Kind: "role", Name: roleID, Passed: true}
	for _, api := range required {
		var missing []string
		for _, scope := range api.Scopes {
			if !granted[api.Audience+" "+scope] {
				missing = append(missing, scope)
			}
		}
		if len(missing) > 0 {
			check.Passed = false
			check.Details = append(check.Details, "missing on "+api.Audience+": "+strings.Join(missing, " "))
		}
	}
	return check
}

// mcpPlanner reads the tenant and turns the config into an ordered plan:
// tenant settings, connections, APIs, OBO clients, then client grants.
// Each resource type is listed once and matched in memory, so the number of
// reads does not grow with the number of MCP servers and downstream APIs.
type mcpPlanner struct {
	cli  *cli
	cfg  *mcpConfig
	plan *mcpPlan

	connectionsByName map[string]*management.Connection
	apisByIdentifier  map[string]*management.ResourceServer
	// Existing resource_server clients keyed by their linked API identifier.
	clientsByAPI map[string]*management.Client
	userGrants   []*managementv3.ClientGrantResponseContent
}

func buildMCPPlan(ctx context.Context, cli *cli, cfg *mcpConfig) (*mcpPlan, error) {
	p := &mcpPlanner{cli: cli, cfg: cfg, plan: &mcpPlan{}}

	if err := p.planTenantSettings(ctx); err != nil {
		return nil, err
	}
	if err := p.loadConnections(ctx); err != nil {
		return nil, err
	}
	if err := p.planDomainConnections(); err != nil {
		return nil, err
	}
	for _, load := range []func(context.Context) error{p.loadAPIs, p.loadOBOClients, p.loadUserGrants} {
		if err := load(ctx); err != nil {
			return nil, err
		}
	}

	serverKeys := slices.Sorted(maps.Keys(cfg.MCPServers))
	apiKeys := slices.Sorted(maps.Keys(cfg.DownstreamAPIs))

	for _, key := range serverKeys {
		server := cfg.MCPServers[key]
		scopes := cfg.mcpServerScopes(key)
		p.planResourceServer(server.displayName(key), server.Audience, scopes, false)
		p.plan.RolePermissions = append(p.plan.RolePermissions, mcpTargetResult{Name: server.displayName(key), Audience: server.Audience, Scopes: scopes.scopes()})
	}
	for _, key := range apiKeys {
		api := cfg.DownstreamAPIs[key]
		scopes := cfg.downstreamAPIScopes(key)
		p.planResourceServer(api.displayName(key), api.Audience, scopes, true)
		p.plan.RolePermissions = append(p.plan.RolePermissions, mcpTargetResult{Name: api.displayName(key), Audience: api.Audience, Scopes: scopes.scopes()})
	}

	for _, key := range serverKeys {
		server := cfg.MCPServers[key]
		result := &mcpServerResult{Name: server.displayName(key), Audience: server.Audience, Organization: server.Organization}
		p.plan.Servers = append(p.plan.Servers, result)

		p.planOBOClient(server, result)
		p.planThirdPartyGrant(server.Audience, cfg.mcpServerScopes(key).scopes())

		for _, apiKey := range apiKeys {
			scopes := cfg.delegatedScopes(key, apiKey).scopes()
			if len(scopes) == 0 {
				continue
			}
			api := cfg.DownstreamAPIs[apiKey]
			result.Targets = append(result.Targets, mcpTargetResult{Name: api.displayName(apiKey), Audience: api.Audience, Scopes: scopes})
			p.planOBOGrant(result, api.Audience, scopes)
		}
	}

	p.warnPostLoginActions(ctx)

	return p.plan, nil
}

// warnPostLoginActions flags post-login Actions, which also run during the OBO exchange.
// The lookup only feeds a warning, so a failed read (e.g. no read:actions scope) is a warning too.
func (p *mcpPlanner) warnPostLoginActions(ctx context.Context) {
	list, err := p.cli.api.Action.Bindings(ctx, "post-login")
	if err != nil {
		p.plan.Warnings = append(p.plan.Warnings, fmt.Sprintf(
			"Could not read post-login Actions (%v). They also run during On-Behalf-Of token exchange; check that none of them blocks it.", err))
		return
	}

	var names []string
	for _, b := range list.Bindings {
		names = append(names, b.GetDisplayName())
	}
	switch len(names) {
	case 0:
	case 1:
		p.plan.Warnings = append(p.plan.Warnings, fmt.Sprintf(
			"Post-login Action %q also runs during On-Behalf-Of token exchange and may cause it to fail.", names[0]))
	default:
		p.plan.Warnings = append(p.plan.Warnings, fmt.Sprintf(
			"%d post-login Actions also run during On-Behalf-Of token exchange and may cause it to fail: %s.", len(names), strings.Join(names, ", ")))
	}
}

// planTenantSettings enables the tenant settings every MCP deployment needs.
// It only turns settings on; it never turns them off.
func (p *mcpPlanner) planTenantSettings(ctx context.Context) error {
	settings, err := p.cli.apiv3.TenantSettings.Get(ctx, &managementv3.GetTenantSettingsRequestParameters{})
	if err != nil {
		return fmt.Errorf("failed to read tenant settings: %w", err)
	}

	update := &managementv3.UpdateTenantSettingsRequestContent{}
	var details []string

	if settings.GetResourceParameterProfile() != managementv3.TenantSettingsResourceParameterProfileCompatibility {
		profile := managementv3.TenantSettingsResourceParameterProfileCompatibility
		update.ResourceParameterProfile = &profile
		details = append(details, "Resource Parameter Compatibility Profile: on (resource_parameter_profile=compatibility)")
	}
	if !settings.GetAuthorizationResponseIssParameterSupported() {
		update.AuthorizationResponseIssParameterSupported = auth0.Bool(true)
		details = append(details, "Include Issuer in Authorization Responses: on")
	}
	if !settings.GetClientIDMetadataDocumentSupported() {
		update.ClientIDMetadataDocumentSupported = auth0.Bool(true)
		details = append(details, "Client ID Metadata Document (CIMD) registration: on")
	}

	// Read-only: these decide which MCP clients can register, so they are reported, never changed.
	if settings.GetClientIDMetadataDocumentDynamicRegistrationSupported() {
		p.plan.Warnings = append(p.plan.Warnings,
			"CIMD dynamic registration is on: any CIMD client can register itself and request the MCP scopes through the third-party grant.")
	} else {
		p.plan.Warnings = append(p.plan.Warnings,
			`CIMD dynamic registration is off, so MCP clients are rejected ("Unknown client") until each one's metadata URL is registered: `+
				`auth0 api post clients/cimd/register --data '{"external_client_id":"<client metadata URL>"}'.`)
	}
	if flags := settings.GetFlags(); flags.GetEnableDynamicClientRegistration() {
		p.plan.Warnings = append(p.plan.Warnings,
			"Dynamic Client Registration is on: any client can register through /oidc/register and request the MCP scopes through the third-party grant.")
	}

	change := &mcpChange{Action: mcpActionUnchanged, Kind: "tenant settings", Name: p.cli.tenant, Details: details}
	if len(details) > 0 {
		change.Action = mcpActionUpdate
		change.apply = func(ctx context.Context) error {
			_, err := p.cli.apiv3.TenantSettings.Update(ctx, update)
			return err
		}
	}
	p.plan.add(change)
	return nil
}

// planDomainConnections promotes connections to domain level so third-party MCP clients can use them.
func (p *mcpPlanner) planDomainConnections() error {
	if len(p.cfg.Tenant.DomainConnections) == 0 {
		p.plan.Warnings = append(p.plan.Warnings,
			"No tenant.domain_connections declared. Third-party MCP clients can only sign users in through connections promoted to domain level.")
		return nil
	}

	for _, name := range p.cfg.Tenant.DomainConnections {
		connection, ok := p.connectionsByName[name]
		if !ok {
			return fmt.Errorf("connection %q listed in tenant.domain_connections does not exist", name)
		}

		change := &mcpChange{Action: mcpActionUnchanged, Kind: "connection", Name: name, Details: []string{"domain-level connection"}}
		if !connection.GetIsDomainConnection() {
			id := connection.GetID()
			change.Action = mcpActionUpdate
			change.Details = []string{"promote to domain-level connection (is_domain_connection=true)"}
			p.plan.Warnings = append(p.plan.Warnings, fmt.Sprintf(
				"Promoting connection %q to domain level lets every third-party application in the tenant sign users in with it, not only MCP clients.", name))
			change.apply = func(ctx context.Context) error {
				return p.cli.api.Connection.Update(ctx, id, &management.Connection{IsDomainConnection: auth0.Bool(true)})
			}
		}
		p.plan.add(change)
	}
	return nil
}

// planResourceServer creates an API or adds missing scopes to it. MCP server APIs are
// owned by this command, so their token dialect and RBAC are also reconciled. Downstream
// APIs usually already serve other clients, so only scopes are added and drift is reported.
func (p *mcpPlanner) planResourceServer(name, audience string, usage scopeUsage, downstream bool) {
	kind := "MCP server API"
	if downstream {
		kind = "downstream API"
	}

	existing := p.apisByIdentifier[audience]

	scopeDescription := func(scope string) string {
		users := strings.Join(slices.Sorted(slices.Values(usage[scope])), ", ")
		if downstream {
			return "Delegated to MCP server(s): " + users
		}
		return "Required by MCP tool(s): " + users
	}

	if existing == nil {
		scopes := []management.ResourceServerScope{} // Never nil: Auth0 rejects "scopes": null.
		for _, scope := range usage.scopes() {
			scopes = append(scopes, management.ResourceServerScope{Value: auth0.String(scope), Description: auth0.String(scopeDescription(scope))})
		}

		rs := &management.ResourceServer{
			Name:             auth0.String(name),
			Identifier:       auth0.String(audience),
			SigningAlgorithm: auth0.String("RS256"),
			TokenDialect:     auth0.String(mcpTokenDialect),
			EnforcePolicies:  auth0.Bool(true),
			Scopes:           &scopes,
		}
		details := []string{
			"identifier " + audience,
			scopeList(usage.scopes()),
			"RS256, RBAC on, permissions claim in access tokens",
		}
		if downstream {
			rs.SubjectTypeAuthorization = &management.ResourceServerSubjectTypeAuthorization{
				User:   &management.ResourceServerSubjectTypeAuthorizationUser{Policy: auth0.String(mcpGrantPolicy)},
				Client: &management.ResourceServerSubjectTypeAuthorizationClient{Policy: auth0.String(mcpGrantPolicy)},
			}
			// The OBO exchange has no user present to consent, so the first-party OBO client must skip it.
			rs.SkipConsentForVerifiableFirstPartyClients = auth0.Bool(true)
			details = append(details,
				"user and client access require a client grant",
				"user consent skipped for first-party clients (allows the OBO exchange)")
		}

		p.plan.add(&mcpChange{
			Action:  mcpActionCreate,
			Kind:    kind,
			Name:    name,
			Details: details,
			apply: func(ctx context.Context) error {
				return p.cli.api.ResourceServer.Create(ctx, rs)
			},
		})
		return
	}

	scopes := existing.GetScopes()
	var added []string
	for _, scope := range usage.scopes() {
		if !slices.ContainsFunc(scopes, func(s management.ResourceServerScope) bool { return s.GetValue() == scope }) {
			scopes = append(scopes, management.ResourceServerScope{Value: auth0.String(scope), Description: auth0.String(scopeDescription(scope))})
			added = append(added, scope)
		}
	}

	update := &management.ResourceServer{}
	var details []string
	if len(added) > 0 {
		update.Scopes = &scopes
		details = append(details, "add scopes "+strings.Join(added, ", "))
	}

	permissionsClaim := existing.GetTokenDialect() == mcpTokenDialect || existing.GetTokenDialect() == "access_token_authz"
	if !downstream && !existing.GetEnforcePolicies() {
		update.EnforcePolicies = auth0.Bool(true)
		details = append(details, "turn on RBAC")
	}
	if !downstream && !permissionsClaim {
		update.TokenDialect = auth0.String(mcpTokenDialect)
		details = append(details, "include the permissions claim (token_dialect="+mcpTokenDialect+")")
	}
	if downstream && (!existing.GetEnforcePolicies() || !permissionsClaim) {
		p.plan.Warnings = append(p.plan.Warnings, fmt.Sprintf(
			"Downstream API %q does not have RBAC on with a permissions claim, so delegated tokens will not carry the user's permissions. "+
				"This command leaves existing downstream APIs as they are; change it in the Dashboard if your API relies on permissions.", audience))
	}

	// The OBO exchange fails on these, but the API may serve other clients, so they are reported, not changed.
	var issues []string
	if downstream && !existing.GetSkipConsentForVerifiableFirstPartyClients() {
		issues = append(issues, fmt.Sprintf("user consent is not skipped for first-party clients, so On-Behalf-Of exchanges fail. "+
			`Fix by hand: auth0 api patch resource-servers/%s --data '{"skip_consent_for_verifiable_first_party_clients":true}'`, existing.GetID()))
	}
	if downstream && existing.GetSubjectTypeAuthorization().GetUser().GetPolicy() == "deny_all" {
		issues = append(issues, fmt.Sprintf("user access policy is deny_all, so On-Behalf-Of exchanges fail. "+
			`Fix by hand: auth0 api patch resource-servers/%s --data '{"subject_type_authorization":{"user":{"policy":%q}}}'`, existing.GetID(), mcpGrantPolicy))
	}

	change := &mcpChange{Action: mcpActionUnchanged, Kind: kind, Name: name, Details: []string{"identifier " + audience}, Issues: issues}
	if len(details) > 0 {
		id := existing.GetID()
		change.Action = mcpActionUpdate
		change.Details = details
		change.apply = func(ctx context.Context) error {
			return p.cli.api.ResourceServer.Update(ctx, id, update)
		}
	}
	p.plan.add(change)
}

// loadConnections lists connections once, only when the config promotes any.
func (p *mcpPlanner) loadConnections(ctx context.Context) error {
	p.connectionsByName = map[string]*management.Connection{}
	if len(p.cfg.Tenant.DomainConnections) == 0 {
		return nil
	}
	for page := 0; ; page++ {
		list, err := p.cli.api.Connection.List(ctx, management.Page(page), management.PerPage(100), management.IncludeTotals(true))
		if err != nil {
			return fmt.Errorf("failed to list connections: %w", err)
		}
		for _, connection := range list.Connections {
			p.connectionsByName[connection.GetName()] = connection
		}
		if !list.HasNext() {
			return nil
		}
	}
}

func (p *mcpPlanner) loadAPIs(ctx context.Context) error {
	p.apisByIdentifier = map[string]*management.ResourceServer{}
	for page := 0; ; page++ {
		list, err := p.cli.api.ResourceServer.List(ctx, management.Page(page), management.PerPage(100), management.IncludeTotals(true))
		if err != nil {
			return fmt.Errorf("failed to list APIs: %w", err)
		}
		for _, api := range list.ResourceServers {
			p.apisByIdentifier[api.GetIdentifier()] = api
		}
		if !list.HasNext() {
			return nil
		}
	}
}

// loadUserGrants lists client grants once and keeps the user-subject ones, which include the
// third-party and OBO grants. The API rejects a subject_type filter without a client or audience.
func (p *mcpPlanner) loadUserGrants(ctx context.Context) error {
	page, err := p.cli.apiv3.ClientGrant.List(ctx, &managementv3.ListClientGrantsRequestParameters{Take: auth0.Int(100)})
	if err != nil {
		return fmt.Errorf("failed to list client grants: %w", err)
	}
	p.userGrants = nil
	iter := page.Iterator()
	for iter.Next(ctx) {
		if grant := iter.Current(); grant.GetSubjectType() == managementv3.ClientGrantSubjectTypeEnumUser {
			p.userGrants = append(p.userGrants, grant)
		}
	}
	if err := iter.Err(); err != nil {
		return fmt.Errorf("failed to list client grants: %w", err)
	}
	return nil
}

func (p *mcpPlanner) loadOBOClients(ctx context.Context) error {
	p.clientsByAPI = map[string]*management.Client{}
	for page := 0; ; page++ {
		list, err := p.cli.api.Client.List(ctx,
			management.Parameter("app_type", "resource_server"),
			management.Page(page),
			management.PerPage(100),
			management.IncludeTotals(true),
		)
		if err != nil {
			return fmt.Errorf("failed to list applications: %w", err)
		}
		for _, client := range list.Clients {
			if id := client.GetResourceServerIdentifier(); id != "" {
				p.clientsByAPI[id] = client
			}
		}
		if !list.HasNext() {
			return nil
		}
	}
}

// planOBOClient creates or reconciles the confidential client linked to the MCP server API.
// It is the only component that holds the credential used for On-Behalf-Of exchange.
func (p *mcpPlanner) planOBOClient(server mcpServerConfig, result *mcpServerResult) {
	organizationUsage := "allow"
	if server.Organization == "disabled" {
		organizationUsage = "deny"
	}
	name := result.Name + " (MCP On-Behalf-Of)"

	existing, ok := p.clientsByAPI[server.Audience]
	if !ok {
		client := &management.Client{
			Name:                     auth0.String(name),
			Description:              auth0.String("Confidential client the " + result.Name + " MCP server uses to call downstream APIs on the user's behalf. Managed by auth0 mcp init."),
			AppType:                  auth0.String("resource_server"),
			IsFirstParty:             auth0.Bool(true),
			OIDCConformant:           auth0.Bool(true),
			ResourceServerIdentifier: auth0.String(server.Audience),
			TokenExchange:            &management.ClientTokenExchange{AllowAnyProfileOfType: &[]string{mcpOBOProfileType}},
			OrganizationUsage:        auth0.String(organizationUsage),
		}
		p.plan.add(&mcpChange{
			Action: mcpActionCreate,
			Kind:   "OBO client",
			Name:   name,
			Details: []string{
				"first-party, confidential, linked to " + server.Audience,
				"token exchange profile " + mcpOBOProfileType,
				"organization_usage " + organizationUsage,
			},
			apply: func(ctx context.Context) error {
				if err := p.cli.api.Client.Create(ctx, client); err != nil {
					return err
				}
				result.ClientID = client.GetClientID()
				return nil
			},
		})
		return
	}

	result.ClientID = existing.GetClientID()
	update := &management.Client{}
	var details []string

	profiles := existing.GetTokenExchange().GetAllowAnyProfileOfType()
	if !slices.Contains(profiles, mcpOBOProfileType) {
		profiles = append(profiles, mcpOBOProfileType)
		update.TokenExchange = &management.ClientTokenExchange{AllowAnyProfileOfType: &profiles}
		details = append(details, "allow token exchange profile "+mcpOBOProfileType)
	}
	if !existing.GetIsFirstParty() {
		update.IsFirstParty = auth0.Bool(true)
		details = append(details, "make first-party (required for On-Behalf-Of exchange)")
	}
	if !existing.GetOIDCConformant() {
		update.OIDCConformant = auth0.Bool(true)
		details = append(details, "make OIDC conformant")
	}
	if existing.GetOrganizationUsage() != organizationUsage {
		update.OrganizationUsage = auth0.String(organizationUsage)
		details = append(details, "set organization_usage "+organizationUsage)
	}

	change := &mcpChange{Action: mcpActionUnchanged, Kind: "OBO client", Name: existing.GetName(), Details: []string{"client ID " + result.ClientID}}
	if len(details) > 0 {
		change.Action = mcpActionUpdate
		change.Details = details
		change.apply = func(ctx context.Context) error {
			return p.cli.api.Client.Update(ctx, result.ClientID, update)
		}
	}
	p.plan.add(change)
}

// planThirdPartyGrant lets third-party MCP clients (registered through CIMD)
// request user tokens for the MCP server API.
func (p *mcpPlanner) planThirdPartyGrant(audience string, scopes []string) {
	defaultFor := managementv3.ClientGrantDefaultForEnumThirdPartyClients
	p.planGrant("third-party MCP clients → "+audience, func(g *managementv3.ClientGrantResponseContent) bool {
		return g.GetDefaultFor() == defaultFor && g.GetAudience() == audience
	}, scopes, func() *managementv3.CreateClientGrantRequestContent {
		return &managementv3.CreateClientGrantRequestContent{DefaultFor: &defaultFor, Audience: audience}
	})
}

// planOBOGrant lets the MCP server's OBO client obtain user-delegated tokens for one downstream API.
// If the OBO client does not exist yet, no grant matches and one is created.
func (p *mcpPlanner) planOBOGrant(result *mcpServerResult, audience string, scopes []string) {
	p.planGrant(result.Name+" → "+audience, func(g *managementv3.ClientGrantResponseContent) bool {
		return result.ClientID != "" && g.GetClientID() == result.ClientID && g.GetAudience() == audience
	}, scopes, func() *managementv3.CreateClientGrantRequestContent {
		return &managementv3.CreateClientGrantRequestContent{ClientID: auth0.String(result.ClientID), Audience: audience}
	})
}

// planGrant creates a user-subject grant, adds missing scopes to the existing one, or replaces its allow_all_scopes with the scopes.
func (p *mcpPlanner) planGrant(
	name string,
	match func(*managementv3.ClientGrantResponseContent) bool,
	scopes []string,
	newGrant func() *managementv3.CreateClientGrantRequestContent,
) {
	i := slices.IndexFunc(p.userGrants, match)
	if i < 0 {
		p.addGrantCreate(name, scopes, newGrant)
		return
	}

	grant := p.userGrants[i]
	if grant.GetAllowAllScopes() {
		change := &mcpChange{Action: mcpActionUnchanged, Kind: "client grant", Name: name, Details: []string{mcpAllowAllScopesDetail}}
		if len(scopes) > 0 {
			// Auth0 rejects a scope list alongside allow_all_scopes, so both change in one update.
			id := grant.GetID()
			change.Action = mcpActionUpdate
			change.Details = []string{"replace allow_all_scopes with scopes " + strings.Join(scopes, ", ")}
			change.apply = func(ctx context.Context) error {
				_, err := p.cli.apiv3.ClientGrant.Update(ctx, id, &managementv3.UpdateClientGrantRequestContent{AllowAllScopes: auth0.Bool(false), Scope: scopes})
				return err
			}
		}
		p.plan.add(change)
		return
	}
	existing := grant.GetScope()
	var missing []string
	for _, scope := range scopes {
		if !slices.Contains(existing, scope) {
			missing = append(missing, scope)
		}
	}

	change := &mcpChange{Action: mcpActionUnchanged, Kind: "client grant", Name: name, Details: []string{"user-delegated, " + scopeList(existing)}}
	if len(missing) > 0 {
		id := grant.GetID()
		all := append(slices.Clone(existing), missing...)
		change.Action = mcpActionUpdate
		change.Details = []string{"add scopes " + strings.Join(missing, ", ")}
		change.apply = func(ctx context.Context) error {
			_, err := p.cli.apiv3.ClientGrant.Update(ctx, id, &managementv3.UpdateClientGrantRequestContent{Scope: all})
			return err
		}
	}
	p.plan.add(change)
}

func (p *mcpPlanner) addGrantCreate(name string, scopes []string, newGrant func() *managementv3.CreateClientGrantRequestContent) {
	detail := "user-delegated, " + scopeList(scopes)
	if len(scopes) == 0 {
		detail = mcpAllowAllScopesDetail
	}
	p.plan.add(&mcpChange{
		Action:  mcpActionCreate,
		Kind:    "client grant",
		Name:    name,
		Details: []string{detail},
		apply: func(ctx context.Context) error {
			// Built at apply time so a grant for a just-created OBO client gets its new client ID.
			grant := newGrant()
			userSubject := managementv3.ClientGrantSubjectTypeEnumUser
			grant.SubjectType = &userSubject
			grant.Scope = scopes
			if len(scopes) == 0 {
				// Auth0 rejects a grant with no scopes. On a server whose tools need none, allowing
				// all scopes of an API that has none grants only sign-in.
				grant.AllowAllScopes = auth0.Bool(true)
			}
			_, err := p.cli.apiv3.ClientGrant.Create(ctx, grant)
			return err
		},
	})
}

func renderMCPPlan(cli *cli, plan *mcpPlan) {
	if cli.json || cli.jsonCompact {
		renderMCPJSON(cli, plan)
		return
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", ansi.Bold("MCP delegation plan for "+cli.tenant))
	for _, change := range plan.Changes {
		symbol := map[string]string{
			mcpActionCreate:    ansi.Green("+ create"),
			mcpActionUpdate:    ansi.Yellow("~ update"),
			mcpActionUnchanged: ansi.Faint("= ok    "),
		}[change.Action]
		fmt.Fprintf(&b, "%s  %s %s\n", symbol, change.Kind, ansi.Bold(change.Name))
		for _, detail := range change.Details {
			fmt.Fprintf(&b, "              %s\n", ansi.Faint(detail))
		}
		for _, issue := range change.Issues {
			fmt.Fprintf(&b, "              %s %s\n", ansi.Yellow("!"), issue)
		}
	}
	for _, warning := range plan.Warnings {
		fmt.Fprintf(&b, "\n%s %s\n", ansi.Yellow("!"), warning)
	}
	fmt.Fprintf(&b, "\n%d change(s) to apply. Organizations, members and role assignments are not changed.\n", plan.pending())

	cli.renderer.Output(b.String())
}

func renderMCPResult(cli *cli, plan *mcpPlan) {
	if cli.json || cli.jsonCompact {
		renderMCPJSON(cli, plan)
		return
	}

	cli.renderer.Successf("Applied %d change(s).", plan.pending())

	var b strings.Builder
	for _, server := range plan.Servers {
		fmt.Fprintf(&b, "\n%s\n", ansi.Bold("MCP server "+server.Name))
		fmt.Fprintf(&b, "  AUTH0_DOMAIN=%s\n", cli.tenant)
		fmt.Fprintf(&b, "  AUTH0_AUDIENCE=%s\n", server.Audience)
		fmt.Fprintf(&b, "  AUTH0_CLIENT_ID=%s\n", server.ClientID)
		fmt.Fprintf(&b, "  AUTH0_CLIENT_SECRET=%s\n", ansi.Faint("run: auth0 apps show "+server.ClientID+" --reveal-secrets"))
		for _, target := range server.Targets {
			fmt.Fprintf(&b, "  %s %s %s\n", ansi.Faint("→"), target.Audience, ansi.Faint("scopes "+strings.Join(target.Scopes, " ")))
		}
	}
	fmt.Fprintf(&b, "\nNext: give users a role with these permissions. Without them, tokens carry no scopes and every tool call is refused.\n")
	for _, api := range plan.RolePermissions {
		fmt.Fprintf(&b, "  %s %s\n", api.Audience, ansi.Faint(strings.Join(api.Scopes, " ")))
	}
	fmt.Fprintf(&b, "Use %s and %s.\n", ansi.Cyan("auth0 roles permissions add"), ansi.Cyan("auth0 users roles assign"))
	if slices.ContainsFunc(plan.Servers, func(s *mcpServerResult) bool { return s.Organization != "disabled" }) {
		fmt.Fprintf(&b, "\nFor sign-in through an Organization, also:\n")
		fmt.Fprintf(&b, "  allow third-party apps in each Organization (third_party_client_access: allow)\n")
		fmt.Fprintf(&b, "  set organization_usage to allow on each MCP client\n")
		fmt.Fprintf(&b, "  assign the roles within the Organization; Organization sign-ins ignore tenant-wide roles\n")
	}
	fmt.Fprintf(&b, "\n%s\n", mcpOBOPrerequisite)

	cli.renderer.Output(b.String())
}

func renderMCPJSON(cli *cli, result any) {
	if cli.renderer.Format == display.OutputFormatJSONCompact || cli.renderer.AgentMode {
		cli.renderer.JSONCompactResult(result)
		return
	}
	cli.renderer.JSONResult(result)
}

// mcpVerifyFixes names only the fixes that apply to the failed checks.
func mcpVerifyFixes(result *mcpVerifyResult, configPath string) string {
	var byInit, manual, roles bool
	for _, check := range result.Checks {
		if check.Passed {
			continue
		}
		byInit = byInit || check.fixedByInit
		manual = manual || check.manualFix
		roles = roles || check.Kind == "role"
	}

	var fixes string
	if byInit {
		fixes += fmt.Sprintf(" Run %s to fix the tenant.", ansi.Cyan("auth0 mcp init --config "+configPath))
	}
	if manual {
		fixes += " Fix the problems listed above by hand: init leaves existing APIs as they are."
	}
	if roles {
		fixes += fmt.Sprintf(" Run %s to fix roles.", ansi.Cyan("auth0 roles permissions add"))
	}
	return fixes
}

func renderMCPVerify(cli *cli, result *mcpVerifyResult, configPath string) {
	if cli.json || cli.jsonCompact {
		renderMCPJSON(cli, result)
		return
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s\n\n", ansi.Bold("MCP delegation check for "+cli.tenant))
	for _, check := range result.Checks {
		symbol := ansi.Green("✓")
		if !check.Passed {
			symbol = ansi.Red("✗")
		}
		fmt.Fprintf(&b, "%s  %s %s\n", symbol, check.Kind, ansi.Bold(check.Name))
		for _, detail := range check.Details {
			fmt.Fprintf(&b, "       %s\n", ansi.Faint(detail))
		}
	}
	for _, warning := range result.Warnings {
		fmt.Fprintf(&b, "\n%s %s\n", ansi.Yellow("!"), warning)
	}

	if failed := result.failed(); failed > 0 {
		fmt.Fprintf(&b, "\n%d of %d check(s) failed.%s\n", failed, len(result.Checks), mcpVerifyFixes(result, configPath))
	} else {
		fmt.Fprintf(&b, "\nAll %d check(s) passed.\n", len(result.Checks))
	}

	cli.renderer.Output(b.String())
}
