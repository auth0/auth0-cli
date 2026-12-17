---
layout: home
has_toc: false
---

![Auth0 CLI](https://cdn.auth0.com/website/cdts/banners/auth0-cli-banner.png)

Build, manage and test your [Auth0](https://auth0.com/) integrations from the command line.

## Installation

### Linux and macOS

Install via [Homebrew](https://brew.sh/):

```
brew install auth0
```

{: .note }
The CLI is now available in the official Homebrew core, so a custom tap is no longer needed. If you previously installed via the `auth0/auth0-cli` tap, migrate with:

```
brew uninstall auth0 && brew untap auth0/auth0-cli
brew install auth0
```

Install via [cURL](https://curl.se/):

Download the binary, which is placed in `./auth0`:

```
curl -sSfL https://raw.githubusercontent.com/auth0/auth0-cli/main/install.sh | sh -s -- -b .
```

Optionally, to run the binary from any directory, move it to a place in your `$PATH`:

```
sudo mv ./auth0 /usr/local/bin
```

### Windows

Install via [Scoop](https://scoop.sh/):

```
scoop install auth0
```

{: .note }
The CLI is now available in the official Scoop `main` bucket (enabled by default), so a custom bucket is no longer needed. If you previously installed from the `auth0/scoop-auth0-cli` bucket, migrate with:

```
scoop uninstall auth0 && scoop bucket rm auth0
scoop install auth0
```

Install via [Powershell](https://learn.microsoft.com/en-us/powershell/):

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

## Installing the Beta

Want to try pre-release features? Install the beta build instead of the stable release.

{: .warning }
This is a **beta release** of the Auth0 CLI and is not yet generally available. Features and behavior may change before the final release.

{: .warning }
The beta release does not fully support the interactive **device authorization** login flow (`auth0 login` as a user). We recommend authenticating with **machine-to-machine (M2M)** client credentials while using the beta. See [Authenticating to Your Tenant](#authenticating-to-your-tenant) for details.

### Beta on Linux and macOS

Install via [Homebrew](https://brew.sh/):

```
brew tap auth0/auth0-cli && brew install auth0-beta
```

The `auth0-beta` formula installs the beta build as the `auth0` binary. Run it with `auth0` once installed.

Install via [cURL](https://curl.se/):

Download the binary, which is placed in `./auth0`:

```
curl -sSfL https://raw.githubusercontent.com/auth0/auth0-cli/beta/install.sh | sh -s -- -b .
```

Optionally, to run the binary from any directory, move it to a place in your `$PATH`:

```
sudo mv ./auth0 /usr/local/bin
```

### Beta on Windows

Install via [Scoop](https://scoop.sh/):

```
scoop bucket add auth0 https://github.com/auth0/scoop-auth0-cli.git
scoop install auth0-beta
```

The `auth0-beta` manifest installs the beta build as the `auth0` binary. Run it with `auth0` once installed.

Install via [Powershell](https://learn.microsoft.com/en-us/powershell/):

```
#fetch latest beta release information
$latestRelease = (Invoke-RestMethod -Uri "https://api.github.com/repos/auth0/auth0-cli/releases") | Where-Object { $_.prerelease -eq $true } | Select-Object -First 1
$latestVersion = $latestRelease.tag_name
$version = $latestVersion -replace "^v"
# Download the binary to the current folder
Invoke-WebRequest -Uri "https://github.com/auth0/auth0-cli/releases/download/${latestVersion}/auth0-cli_${version}_Windows_x86_64.zip" -OutFile ".\auth0.zip"
Expand-Archive ".\auth0.zip" .\
```

### Beta with Go

```
# Make sure your $GOPATH/bin is exported on your $PATH
# to be able to run the binary from any directory.

# Latest beta code (tip of the beta branch):
go install github.com/auth0/auth0-cli/cmd/auth0@beta

# Or a specific published beta release (reproducible):
# See https://github.com/auth0/auth0-cli/releases for available tags.
go install github.com/auth0/auth0-cli/cmd/auth0@v1.41.0-beta.1
```

{: .note }
Do not use `@latest` for the beta. Go's `@latest` skips pre-release versions, so it always resolves to the stable release instead of a beta.

### Beta manual install

Download the appropriate binary for your environment from the [releases page](https://github.com/auth0/auth0-cli/releases) and select the most recent pre-release. Then follow the same extraction and `PATH` steps described in the Manual section above and run `./auth0`.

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
- [auth0 feedback](auth0_feedback.md) - Send feedback about the Auth0 CLI to the Auth0 team
- [auth0 flows](auth0_flows.md) - Manage Flows
- [auth0 forms](auth0_forms.md) - Manage Forms
- [auth0 guardian](auth0_guardian.md) - Manage multi-factor authentication (Guardian)
- [auth0 login](auth0_login.md) - Authenticate the Auth0 CLI
- [auth0 logout](auth0_logout.md) - Log out of a tenant's session
- [auth0 logs](auth0_logs.md) - View tenant logs
- [auth0 network-acl](auth0_network-acl.md) - Manage network ACL settings
- [auth0 orgs](auth0_orgs.md) - Manage resources for organizations
- [auth0 phone](auth0_phone.md) - Manage phone providers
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
- [auth0 users](auth0_users.md) - Manage resources for users

