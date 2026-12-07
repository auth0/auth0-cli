package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/auth0/go-auth0/management"
	managementv3 "github.com/auth0/go-auth0/v3/management"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/auth0/auth0-cli/internal/auth0"
	"github.com/auth0/auth0-cli/internal/auth0/mock"
	"github.com/auth0/auth0-cli/internal/display"
)

const mcpTestConfig = `
tenant:
  domain_connections: [Username-Password-Authentication]
mcp_servers:
  orbit-operations:
    audience: https://orbit.example.com/mcp
    organization: required
    tools:
      list_projects:
        mcp_capabilities: [projects:read]
        targets:
          orbit-work-api:
            api_capabilities: [projects:read]
      prepare_weekly_brief:
        mcp_capabilities: [projects:read, invoices:read]
        targets:
          orbit-work-api:
            api_capabilities: [projects:read]
          orbit-billing-api:
            api_capabilities: [invoices:read]
downstream_apis:
  orbit-work-api:
    audience: https://api.orbit.example.com/work
  orbit-billing-api:
    audience: https://api.orbit.example.com/billing
`

func writeMCPConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "auth0-mcp.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestLoadMCPConfig(t *testing.T) {
	tests := []struct {
		name    string
		config  string
		wantErr string
	}{
		{name: "valid delegation graph", config: mcpTestConfig},
		{
			name:    "unknown field is rejected",
			config:  "mcp_servers:\n  a:\n    audiance: https://a.example.com\n",
			wantErr: "audiance",
		},
		{
			name:    "no MCP servers",
			config:  "downstream_apis:\n  api:\n    audience: https://api.example.com\n",
			wantErr: "declare at least one MCP server",
		},
		{
			name: "audience with trailing whitespace",
			config: `
mcp_servers:
  a: {audience: "https://a.example.com/mcp ", organization: disabled, tools: {t: {mcp_capabilities: [x]}}}
`,
			wantErr: "leading or trailing whitespace",
		},
		{
			name: "MCP audience must be an absolute URL",
			config: `
mcp_servers:
  a: {audience: my-mcp, organization: disabled, tools: {t: {mcp_capabilities: [x]}}}
`,
			wantErr: "must be an absolute URL",
		},
		{
			name: "MCP server and API share an audience",
			config: `
mcp_servers:
  a: {audience: https://a.example.com, organization: disabled, tools: {t: {mcp_capabilities: [x]}}}
downstream_apis:
  api: {audience: https://a.example.com}
`,
			wantErr: "needs its own audience",
		},
		{
			name: "organization policy is required",
			config: `
mcp_servers:
  a: {audience: https://a.example.com, tools: {t: {mcp_capabilities: [x]}}}
`,
			wantErr: "organization must be one of",
		},
		{
			name: "tool without an MCP capability",
			config: `
mcp_servers:
  a: {audience: https://a.example.com, organization: disabled, tools: {t: {}}}
`,
			wantErr: "set mcp_capabilities",
		},
		{
			name: "target not declared as a downstream API",
			config: `
mcp_servers:
  a: {audience: https://a.example.com, organization: disabled, tools: {t: {mcp_capabilities: [x], targets: {missing: {api_capabilities: [y]}}}}}
`,
			wantErr: "targets.missing: not declared under downstream_apis",
		},
		{
			name: "target without an API capability",
			config: `
mcp_servers:
  a: {audience: https://a.example.com, organization: disabled, tools: {t: {mcp_capabilities: [x], targets: {api: {}}}}}
downstream_apis:
  api: {audience: https://api.example.com}
`,
			wantErr: "set api_capabilities",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadMCPConfig(writeMCPConfig(t, tt.config))
			if tt.wantErr == "" {
				assert.NoError(t, err)
				return
			}
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestMCPInitCmd_RequiresConfig(t *testing.T) {
	cmd := mcpInitCmd(&cli{})
	err := cmd.RunE(cmd, nil)
	assert.EqualError(t, err, "a config file is required: pass --config auth0-mcp.yaml (run 'auth0 mcp init --sample' to create one)")
}

func TestMCPInitCmd_Sample(t *testing.T) {
	tests := []struct {
		name     string
		existing string
		force    bool
		wantErr  string
		wantFile string
	}{
		{name: "writes a sample that init can load", wantFile: mcpSampleConfig},
		{name: "keeps an existing file without --force", existing: "mine", wantErr: "already exists: pass --force", wantFile: "mine"},
		{name: "replaces an existing file with --force", existing: "mine", force: true, wantFile: mcpSampleConfig},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "auth0-mcp.yaml")
			if tt.existing != "" {
				require.NoError(t, os.WriteFile(path, []byte(tt.existing), 0600))
			}

			cmd := mcpInitCmd(&cli{renderer: &display.Renderer{MessageWriter: io.Discard, ResultWriter: io.Discard}})
			args := []string{"--sample", "--config", path}
			if tt.force {
				args = append(args, "--force")
			}
			cmd.SetArgs(args)

			err := cmd.Execute()
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
				_, err = loadMCPConfig(path)
				assert.NoError(t, err)
			}

			got, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, tt.wantFile, string(got))
		})
	}
}

func TestMCPConfigScopes(t *testing.T) {
	cfg, err := loadMCPConfig(writeMCPConfig(t, mcpTestConfig))
	require.NoError(t, err)

	assert.Equal(t, []string{"invoices:read", "projects:read"}, cfg.mcpServerScopes("orbit-operations").scopes())
	assert.Equal(t, []string{"projects:read"}, cfg.delegatedScopes("orbit-operations", "orbit-work-api").scopes())
	assert.Equal(t, []string{"invoices:read"}, cfg.delegatedScopes("orbit-operations", "orbit-billing-api").scopes())
}

type mcpTestMocks struct {
	tenant     *mock.MockTenantSettingsAPIV3
	connection *mock.MockConnectionAPI
	api        *mock.MockResourceServerAPI
	client     *mock.MockClientAPI
	grant      *mock.MockClientGrantAPIV3
	action     *mock.MockActionAPI
	role       *mock.MockRoleAPI
}

func newMCPTestCLI(t *testing.T) (*cli, *mcpTestMocks) {
	ctrl := gomock.NewController(t)
	m := &mcpTestMocks{
		tenant:     mock.NewMockTenantSettingsAPIV3(ctrl),
		connection: mock.NewMockConnectionAPI(ctrl),
		api:        mock.NewMockResourceServerAPI(ctrl),
		client:     mock.NewMockClientAPI(ctrl),
		grant:      mock.NewMockClientGrantAPIV3(ctrl),
		action:     mock.NewMockActionAPI(ctrl),
		role:       mock.NewMockRoleAPI(ctrl),
	}
	return &cli{
		tenant:   "orbit.us.auth0.com",
		renderer: &display.Renderer{MessageWriter: io.Discard, ResultWriter: io.Discard},
		api:      &auth0.API{Connection: m.connection, ResourceServer: m.api, Client: m.client, Action: m.action, Role: m.role},
		apiv3:    &auth0.APIV3{TenantSettings: m.tenant, ClientGrant: m.grant},
	}, m
}

func grantPage(grants ...*managementv3.ClientGrantResponseContent) *auth0.ClientGrantPage {
	return &auth0.ClientGrantPage{
		Results:      grants,
		NextPageFunc: noNextPage[*string, *managementv3.ClientGrantResponseContent, *managementv3.ListClientGrantPaginatedResponseContent](),
	}
}

// expectFreshTenantReads mocks the planner's reads on a tenant with none of the MCP resources yet.
// Each resource type is read once, however many APIs and grants the config declares.
func expectFreshTenantReads(m *mcpTestMocks) {
	m.tenant.EXPECT().Get(gomock.Any(), gomock.Any()).Return(&managementv3.GetTenantSettingsResponseContent{}, nil)
	m.connection.EXPECT().List(gomock.Any(), gomock.Any()).Return(&management.ConnectionList{Connections: []*management.Connection{
		{ID: auth0.String("con_1"), Name: auth0.String("Username-Password-Authentication"), IsDomainConnection: auth0.Bool(false)},
	}}, nil)
	m.api.EXPECT().List(gomock.Any(), gomock.Any()).Return(&management.ResourceServerList{}, nil)
	m.client.EXPECT().List(gomock.Any(), gomock.Any()).Return(&management.ClientList{}, nil)
	m.grant.EXPECT().List(gomock.Any(), gomock.Any()).Return(grantPage(), nil)
	m.action.EXPECT().Bindings(gomock.Any(), "post-login").Return(&management.ActionBindingList{}, nil)
}

func TestBuildMCPPlan_FreshTenant(t *testing.T) {
	cfg, err := loadMCPConfig(writeMCPConfig(t, mcpTestConfig))
	require.NoError(t, err)
	cli, m := newMCPTestCLI(t)
	ctx := context.Background()

	expectFreshTenantReads(m)
	plan, err := buildMCPPlan(ctx, cli, cfg)
	require.NoError(t, err)

	var kinds []string
	for _, change := range plan.Changes {
		kinds = append(kinds, change.Action+" "+change.Kind+" "+change.Name)
	}
	assert.Equal(t, []string{
		"update tenant settings orbit.us.auth0.com",
		"update connection Username-Password-Authentication",
		"create MCP server API orbit-operations",
		"create downstream API orbit-billing-api",
		"create downstream API orbit-work-api",
		"create OBO client orbit-operations (MCP On-Behalf-Of)",
		"create client grant third-party MCP clients → https://orbit.example.com/mcp",
		"create client grant orbit-operations → https://api.orbit.example.com/billing",
		"create client grant orbit-operations → https://api.orbit.example.com/work",
	}, kinds)
	require.Len(t, plan.Warnings, 1, "a fresh tenant has no post-login Actions")
	assert.Contains(t, plan.Warnings[0], "CIMD dynamic registration is off", "MCP clients must be registered one by one")
	assert.Equal(t, []mcpTargetResult{
		{Name: "orbit-operations", Audience: "https://orbit.example.com/mcp", Scopes: []string{"invoices:read", "projects:read"}},
		{Name: "orbit-billing-api", Audience: "https://api.orbit.example.com/billing", Scopes: []string{"invoices:read"}},
		{Name: "orbit-work-api", Audience: "https://api.orbit.example.com/work", Scopes: []string{"projects:read"}},
	}, plan.RolePermissions, "roles must grant permissions on the MCP API and on each downstream API")
	assert.Len(t, plan.Changes[0].Details, 3, "compatibility profile, issuer parameter and CIMD are enabled")

	m.tenant.EXPECT().Update(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, u *managementv3.UpdateTenantSettingsRequestContent, _ ...any) (*managementv3.UpdateTenantSettingsResponseContent, error) {
			assert.Equal(t, managementv3.TenantSettingsResourceParameterProfileCompatibility, *u.ResourceParameterProfile)
			assert.True(t, *u.AuthorizationResponseIssParameterSupported)
			assert.True(t, *u.ClientIDMetadataDocumentSupported)
			return nil, nil
		})
	m.connection.EXPECT().Update(gomock.Any(), "con_1", gomock.Any()).Return(nil)
	m.api.EXPECT().Create(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, rs *management.ResourceServer, _ ...any) error {
		assert.Equal(t, mcpTokenDialect, rs.GetTokenDialect())
		assert.True(t, rs.GetEnforcePolicies())
		if rs.GetIdentifier() != "https://orbit.example.com/mcp" {
			assert.Equal(t, mcpGrantPolicy, rs.GetSubjectTypeAuthorization().GetUser().GetPolicy())
			assert.True(t, rs.GetSkipConsentForVerifiableFirstPartyClients(), "downstream APIs let the first-party OBO client skip consent")
		} else {
			assert.Nil(t, rs.SkipConsentForVerifiableFirstPartyClients, "the MCP API is reached by third-party clients, so consent stays on")
		}
		return nil
	}).Times(3)
	m.client.EXPECT().Create(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, c *management.Client, _ ...any) error {
		assert.Equal(t, "resource_server", c.GetAppType())
		assert.Equal(t, "https://orbit.example.com/mcp", c.GetResourceServerIdentifier())
		assert.Equal(t, []string{mcpOBOProfileType}, c.GetTokenExchange().GetAllowAnyProfileOfType())
		assert.Equal(t, "allow", c.GetOrganizationUsage())
		c.ClientID = auth0.String("obo_client")
		return nil
	})

	var grants []*managementv3.CreateClientGrantRequestContent
	m.grant.EXPECT().Create(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, g *managementv3.CreateClientGrantRequestContent, _ ...any) (*managementv3.CreateClientGrantResponseContent, error) {
			grants = append(grants, g)
			return nil, nil
		}).Times(3)

	require.NoError(t, applyMCPPlan(ctx, plan))

	require.Len(t, grants, 3)
	assert.Equal(t, managementv3.ClientGrantDefaultForEnumThirdPartyClients, *grants[0].DefaultFor)
	assert.Equal(t, []string{"invoices:read", "projects:read"}, grants[0].Scope)
	for _, g := range grants[1:] {
		assert.Equal(t, "obo_client", *g.ClientID, "the grant uses the client ID created earlier in the same run")
		assert.Equal(t, managementv3.ClientGrantSubjectTypeEnumUser, *g.SubjectType)
	}
	assert.Equal(t, []string{"invoices:read"}, grants[1].Scope)
	assert.Equal(t, "obo_client", plan.Servers[0].ClientID)
}

func TestApplyMCPPlan_StopsAtFirstFailure(t *testing.T) {
	cfg, err := loadMCPConfig(writeMCPConfig(t, mcpTestConfig))
	require.NoError(t, err)
	cli, m := newMCPTestCLI(t)
	ctx := context.Background()

	expectFreshTenantReads(m)
	plan, err := buildMCPPlan(ctx, cli, cfg)
	require.NoError(t, err)

	boom := errors.New("token exchange is not enabled for this tenant")
	m.tenant.EXPECT().Update(gomock.Any(), gomock.Any()).Return(nil, nil)
	m.connection.EXPECT().Update(gomock.Any(), "con_1", gomock.Any()).Return(nil)
	m.api.EXPECT().Create(gomock.Any(), gomock.Any()).Return(nil).Times(3)
	m.client.EXPECT().Create(gomock.Any(), gomock.Any()).Return(boom)
	// No grant.Create expectation: the grants after the failed OBO client must not run.

	err = applyMCPPlan(ctx, plan)
	require.ErrorIs(t, err, boom)
	assert.ErrorContains(t, err, `failed to create OBO client "orbit-operations (MCP On-Behalf-Of)"`)
	assert.ErrorContains(t, err, "applied 5 of 9 change(s) before this failure; not attempted: "+
		"client grant third-party MCP clients → https://orbit.example.com/mcp, "+
		"client grant orbit-operations → https://api.orbit.example.com/billing, "+
		"client grant orbit-operations → https://api.orbit.example.com/work")
}

func TestMCPInitCmd_FailsWhenApplyDoesNotConverge(t *testing.T) {
	path := writeMCPConfig(t, mcpTestConfig)
	cli, m := newMCPTestCLI(t)
	cli.force = true

	expectFreshTenantReads(m) // Plan.
	m.tenant.EXPECT().Update(gomock.Any(), gomock.Any()).Return(nil, nil)
	m.connection.EXPECT().Update(gomock.Any(), "con_1", gomock.Any()).Return(nil)
	m.api.EXPECT().Create(gomock.Any(), gomock.Any()).Return(nil).Times(3)
	m.client.EXPECT().Create(gomock.Any(), gomock.Any()).Return(nil)
	m.grant.EXPECT().Create(gomock.Any(), gomock.Any()).Return(nil, nil).Times(3)
	expectFreshTenantReads(m) // Re-read after apply: nothing took effect.

	cmd := mcpInitCmd(cli)
	cmd.SetArgs([]string{"--config", path, "--force"})
	err := cmd.Execute()

	assert.ErrorContains(t, err, "9 step(s) still differ from the config after apply: tenant settings orbit.us.auth0.com, ")
	assert.ErrorContains(t, err, "Run 'auth0 mcp verify --config "+path+"' to see what differs")
}

func TestVerifyMCPConfig(t *testing.T) {
	cfg, err := loadMCPConfig(writeMCPConfig(t, mcpTestConfig))
	require.NoError(t, err)
	cli, m := newMCPTestCLI(t)

	expectFreshTenantReads(m)
	permission := func(audience, name string) *management.Permission {
		return &management.Permission{ResourceServerIdentifier: auth0.String(audience), Name: auth0.String(name)}
	}
	// Two pages: the role grants everything except projects:read on the work API.
	m.role.EXPECT().Permissions(gomock.Any(), "rol_1", gomock.Any()).Return(&management.PermissionList{
		List: management.List{Start: 0, Limit: 2, Total: 3},
		Permissions: []*management.Permission{
			permission("https://orbit.example.com/mcp", "invoices:read"),
			permission("https://orbit.example.com/mcp", "projects:read"),
		},
	}, nil)
	m.role.EXPECT().Permissions(gomock.Any(), "rol_1", gomock.Any()).Return(&management.PermissionList{
		List:        management.List{Start: 2, Limit: 2, Total: 3},
		Permissions: []*management.Permission{permission("https://api.orbit.example.com/billing", "invoices:read")},
	}, nil)

	result, err := verifyMCPConfig(context.Background(), cli, cfg, []string{"rol_1"})
	require.NoError(t, err)

	require.Len(t, result.Checks, 10, "9 plan steps and 1 role")
	assert.Equal(t, 10, result.failed(), "nothing exists yet and the role misses one permission")
	assert.Equal(t, "auth0 mcp init would create it", result.Checks[2].Details[0])
	assert.Equal(t, mcpCheck{
		Kind:    "role",
		Name:    "rol_1",
		Details: []string{"missing on https://api.orbit.example.com/work: projects:read"},
	}, result.Checks[9])
}

func TestBuildMCPPlan_ExistingResources(t *testing.T) {
	cfg, err := loadMCPConfig(writeMCPConfig(t, mcpTestConfig))
	require.NoError(t, err)
	cli, m := newMCPTestCLI(t)
	ctx := context.Background()

	compatibility := managementv3.TenantSettingsResourceParameterProfileCompatibility
	m.tenant.EXPECT().Get(gomock.Any(), gomock.Any()).Return(&managementv3.GetTenantSettingsResponseContent{
		ResourceParameterProfile:                             &compatibility,
		AuthorizationResponseIssParameterSupported:           auth0.Bool(true),
		ClientIDMetadataDocumentSupported:                    auth0.Bool(true),
		ClientIDMetadataDocumentDynamicRegistrationSupported: auth0.Bool(true),
		Flags: &managementv3.TenantSettingsFlags{EnableDynamicClientRegistration: auth0.Bool(true)},
	}, nil)
	m.connection.EXPECT().List(gomock.Any(), gomock.Any()).Return(&management.ConnectionList{Connections: []*management.Connection{
		{Name: auth0.String("Username-Password-Authentication"), IsDomainConnection: auth0.Bool(true)},
	}}, nil)

	scope := func(v string) management.ResourceServerScope {
		return management.ResourceServerScope{Value: auth0.String(v)}
	}
	// Two pages of APIs; an unrelated API is ignored.
	m.api.EXPECT().List(gomock.Any(), gomock.Any()).Return(&management.ResourceServerList{
		List: management.List{Start: 0, Limit: 2, Total: 4},
		ResourceServers: []*management.ResourceServer{
			{ID: auth0.String("rs_mcp"), Identifier: auth0.String("https://orbit.example.com/mcp"), TokenDialect: auth0.String(mcpTokenDialect), EnforcePolicies: auth0.Bool(true),
				Scopes: &[]management.ResourceServerScope{scope("projects:read"), scope("invoices:read")}},
			{ID: auth0.String("rs_other"), Identifier: auth0.String("https://other.example.com")},
		},
	}, nil)
	m.api.EXPECT().List(gomock.Any(), gomock.Any()).Return(&management.ResourceServerList{
		List: management.List{Start: 2, Limit: 2, Total: 4},
		ResourceServers: []*management.ResourceServer{
			{ID: auth0.String("rs_billing"), Identifier: auth0.String("https://api.orbit.example.com/billing"), TokenDialect: auth0.String(mcpTokenDialect), EnforcePolicies: auth0.Bool(true),
				Scopes: &[]management.ResourceServerScope{scope("invoices:read")}},
			// The work API is a live product API without RBAC: only the missing scope is added.
			{ID: auth0.String("rs_work"), Identifier: auth0.String("https://api.orbit.example.com/work"), TokenDialect: auth0.String("access_token"), EnforcePolicies: auth0.Bool(false),
				Scopes: &[]management.ResourceServerScope{scope("projects:write")}},
		},
	}, nil)

	m.client.EXPECT().List(gomock.Any(), gomock.Any()).Return(&management.ClientList{Clients: []*management.Client{{
		ClientID:                 auth0.String("obo_client"),
		Name:                     auth0.String("orbit-operations (MCP On-Behalf-Of)"),
		ResourceServerIdentifier: auth0.String("https://orbit.example.com/mcp"),
		OIDCConformant:           auth0.Bool(true),
		OrganizationUsage:        auth0.String("allow"),
		TokenExchange:            &management.ClientTokenExchange{AllowAnyProfileOfType: &[]string{mcpOBOProfileType}},
	}}}, nil)

	thirdParty := managementv3.ClientGrantDefaultForEnumThirdPartyClients
	user, machine := managementv3.ClientGrantSubjectTypeEnumUser, managementv3.ClientGrantSubjectTypeEnumClient
	m.grant.EXPECT().List(gomock.Any(), gomock.Any()).Return(grantPage(
		&managementv3.ClientGrantResponseContent{ID: auth0.String("cgr_third_party"), DefaultFor: &thirdParty, SubjectType: &user,
			Audience: auth0.String("https://orbit.example.com/mcp"), Scope: []string{"invoices:read", "projects:read"}},
		&managementv3.ClientGrantResponseContent{ID: auth0.String("cgr_billing"), ClientID: auth0.String("obo_client"), SubjectType: &user,
			Audience: auth0.String("https://api.orbit.example.com/billing"), Scope: []string{"invoices:read"}},
		// Neither is the OBO client's user grant to the work API: one is another client's, one is a machine grant.
		&managementv3.ClientGrantResponseContent{ID: auth0.String("cgr_other"), ClientID: auth0.String("other_client"), SubjectType: &user,
			Audience: auth0.String("https://api.orbit.example.com/work"), Scope: []string{"projects:read"}},
		&managementv3.ClientGrantResponseContent{ID: auth0.String("cgr_machine"), ClientID: auth0.String("obo_client"), SubjectType: &machine,
			Audience: auth0.String("https://api.orbit.example.com/work"), Scope: []string{"projects:read"}},
	), nil)
	m.action.EXPECT().Bindings(gomock.Any(), "post-login").Return(&management.ActionBindingList{
		Bindings: []*management.ActionBinding{{DisplayName: auth0.String("sessionMetadata")}},
	}, nil)

	plan, err := buildMCPPlan(ctx, cli, cfg)
	require.NoError(t, err)

	assert.Equal(t, 2, plan.pending(), "only the work API scope and its grant are missing")
	require.Len(t, plan.Warnings, 4)
	assert.Contains(t, plan.Warnings[0], "CIMD dynamic registration is on")
	assert.Contains(t, plan.Warnings[1], "Dynamic Client Registration is on")
	assert.Contains(t, plan.Warnings[2], "https://api.orbit.example.com/work")
	assert.Equal(t, `Post-login Action "sessionMetadata" also runs during On-Behalf-Of token exchange and may cause it to fail.`, plan.Warnings[3])

	m.api.EXPECT().Update(gomock.Any(), "rs_work", gomock.Any()).DoAndReturn(func(_ context.Context, _ string, rs *management.ResourceServer, _ ...any) error {
		assert.Equal(t, []string{"projects:write", "projects:read"}, []string{rs.GetScopes()[0].GetValue(), rs.GetScopes()[1].GetValue()})
		assert.Nil(t, rs.EnforcePolicies, "existing downstream APIs keep their RBAC setting")
		assert.Nil(t, rs.TokenDialect, "existing downstream APIs keep their token dialect")
		return nil
	})
	m.grant.EXPECT().Create(gomock.Any(), gomock.Any()).Return(nil, nil)

	require.NoError(t, applyMCPPlan(ctx, plan))
}

func TestBuildMCPPlan_UnknownDomainConnection(t *testing.T) {
	cfg, err := loadMCPConfig(writeMCPConfig(t, mcpTestConfig))
	require.NoError(t, err)
	cli, m := newMCPTestCLI(t)

	m.tenant.EXPECT().Get(gomock.Any(), gomock.Any()).Return(&managementv3.GetTenantSettingsResponseContent{}, nil)
	m.connection.EXPECT().List(gomock.Any(), gomock.Any()).Return(&management.ConnectionList{}, nil)

	_, err = buildMCPPlan(context.Background(), cli, cfg)
	assert.EqualError(t, err, `connection "Username-Password-Authentication" listed in tenant.domain_connections does not exist`)
}
