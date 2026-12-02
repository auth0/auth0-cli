---
layout: home
---

Build, manage and test your [Auth0](https://auth0.com/) integrations from the command line.

## Installation

### macOS

Install via [Homebrew](https://brew.sh/):

```
brew tap auth0/auth0-cli && brew install auth0
```

### Windows

Install via [Scoop](https://scoop.sh/):

```
scoop bucket add auth0 https://github.com/auth0/scoop-auth0-cli.git && scoop install auth0
```

Install via [Powershell](https://learn.microsoft.com/en-us/powershell/)

```
#fetch latest release information
$apiUrl = "https://api.github.com/repos/auth0/auth0-cli/releases/latest"
$latestRelease = Invoke-RestMethod -Uri $apiUrl
$latestVersion = $latestRelease.tag_name
$version = $latestVersion -replace "^v"
# Download the binary to the current folder
Invoke-WebRequest "https://github.com/auth0/auth0-cli/releases/download/${latestVersion}/auth0-cli_${version}_Windows_x86_64.zip" -OutFile ".\auth0.zip"
Expand-Archive ".\auth0.zip" .\
# To be able to run the binary from any directory, make sure you add it to your '$PATH'
[System.Environment]::SetEnvironmentVariable('PATH', $Env:PATH + ";${pwd}")
```

### Linux

Install via [cURL](https://curl.se/):

```
curl -sSfL https://raw.githubusercontent.com/auth0/auth0-cli/main/install.sh | sh -s -- -b .
```

### Go

Install via [Go](https://go.dev/):

```
go install github.com/auth0/auth0-cli/cmd/auth0@latest
```

### Manual

1. Download the appropriate binary for your environment from the [latest release](https://github.com/auth0/auth0-cli/releases/latest/)
2. Extract the archive
3. Run `./auth0`

Autocompletion instructions for supported platforms available by running `auth0 completion -h`

## Authenticating to Your Tenant

Authenticating to your Auth0 tenant is required for most functions of the CLI. It can be initiated by running:

```
auth0 login
```

There are two ways to authenticate:

- **As a user** - Recommended when invoking on a personal machine or other interactive environment. Facilitated by [device authorization](https://auth0.com/docs/get-started/authentication-and-authorization-flow/device-authorization-flow) flow.
- **As a machine** - Recommended when running on a server or non-interactive environments (ex: CI). Facilitated by [client credentials](https://auth0.com/docs/get-started/authentication-and-authorization-flow/client-credentials-flow) flow. Flags available for bypassing interactive shell.

{: .warning }
Authenticating as a user is not supported for **private cloud** tenants. Instead, those users should authenticate with client credentials.

## Discovering and Scripting Commands

Run `auth0 commands` to see every command in a tree, or `auth0 commands --flat` for a flat list that is easy to scan. Add `--json` (optionally with `--detailed`) for a machine-readable representation.

The help for any command can also be emitted as JSON by combining `--help` with `--json`, for example `auth0 apps create --help --json`. Setting the `AUTH0_AGENT_MODE=1` environment variable makes help emit JSON without needing to pass `--json`, which is convenient for scripts and AI agents.

## Available Commands

- [auth0 actions](auth0_actions.md) - Manage resources for actions
- [auth0 acul](auth0_acul.md) - Advanced Customization the Universal Login experience
- [auth0 agents](auth0_agents.md) - Manage agents (Early Access)
- [auth0 api](auth0_api.md) - Makes an authenticated HTTP request to the Auth0 Management API
- [auth0 apis](auth0_apis.md) - Manage resources for APIs
- [auth0 apps](auth0_apps.md) - Manage resources for applications
- [auth0 client-grants](auth0_client-grants.md) - Manage client grants
- [auth0 commands](auth0_commands.md) - Discover every CLI command in one place, for humans and AI agents
- [auth0 completion](auth0_completion.md) - Setup autocomplete features for this CLI on your terminal
- [auth0 connections](auth0_connections.md) - Manage resources for connections
- [auth0 docs](auth0_docs.md) - Search the Auth0 documentation
- [auth0 domains](auth0_domains.md) - Manage custom domains
- [auth0 email](auth0_email.md) - Manage email settings and configure email providers
- [auth0 event-streams](auth0_event-streams.md) - Manage Event Stream
- [auth0 experimentation](auth0_experimentation.md) - Manage Experiment Center resources
- [auth0 flows](auth0_flows.md) - Manage Flows
- [auth0 forms](auth0_forms.md) - Manage Forms
- [auth0 guardian](auth0_guardian.md) - Manage multi-factor authentication (Guardian)
- [auth0 login](auth0_login.md) - Authenticate the Auth0 CLI
- [auth0 logout](auth0_logout.md) - Log out of a tenant's session
- [auth0 logs](auth0_logs.md) - View tenant logs
- [auth0 mcp](auth0_mcp.md) - Configure Auth0 for MCP servers
- [auth0 network-acl](auth0_network-acl.md) - Manage network ACL settings
- [auth0 orgs](auth0_orgs.md) - Manage resources for organizations
- [auth0 phone](auth0_phone.md) - Manage phone providers
- [auth0 poppy](auth0_poppy.md) - Set up your company for personal agents
- [auth0 protection](auth0_protection.md) - Manage resources for attack protection
- [auth0 quickstarts](auth0_quickstarts.md) - Quickstart support for getting bootstrapped
- [auth0 refresh-tokens](auth0_refresh-tokens.md) - Manage resources for refresh tokens
- [auth0 roles](auth0_roles.md) - Manage resources for roles
- [auth0 rules](auth0_rules.md) - Manage resources for rules
- [auth0 sessions](auth0_sessions.md) - Manage resources for sessions
- [auth0 skills](auth0_skills.md) - Manage Auth0 skills for AI coding assistants
- [auth0 tenant-settings](auth0_tenant-settings.md) - Manage tenant settings
- [auth0 tenants](auth0_tenants.md) - Manage configured tenants
- [auth0 terraform](auth0_terraform.md) - Manage terraform configuration for your Auth0 Tenant
- [auth0 test](auth0_test.md) - Try your Universal Login box or get a token
- [auth0 token-exchange](auth0_token-exchange.md) - Manage token exchange profiles
- [auth0 universal-login](auth0_universal-login.md) - Manage the Universal Login experience
- [auth0 universal-portals](auth0_universal-portals.md) - Set up and audit Universal Portals
- [auth0 users](auth0_users.md) - Manage resources for users

