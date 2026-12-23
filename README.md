<div align="center">
  <h1>Auth0 CLI</h1>

[![GoDoc](https://pkg.go.dev/badge/github.com/auth0/auth0-cli.svg)](https://pkg.go.dev/github.com/auth0/auth0-cli)
[![Go Report Card](https://goreportcard.com/badge/github.com/auth0/auth0-cli?style=flat-square)](https://goreportcard.com/report/github.com/auth0/auth0-cli)
[![Release](https://img.shields.io/github/v/release/auth0/auth0-cli?logo=auth0&include_prereleases&style=flat-square)](https://github.com/auth0/auth0-cli/releases)
[![Codecov](https://img.shields.io/codecov/c/github/auth0/auth0-cli?logo=codecov&style=flat-square)](https://codecov.io/gh/auth0/auth0-cli)
[![License](https://img.shields.io/github/license/auth0/auth0-cli.svg?logo=fossa&style=flat-square)](https://github.com/auth0/auth0-cli/blob/beta/LICENSE)
[![Build Status](https://img.shields.io/github/actions/workflow/status/auth0/auth0-cli/go.yml?branch=beta&style=flat-square&logo=github)](https://github.com/auth0/auth0-cli/actions?query=branch%3Abeta)
[![OpenSSF Scorecard](https://api.securityscorecards.dev/projects/github.com/auth0/auth0-cli/badge?style=flat-square)](https://securityscorecards.dev/viewer/?uri=github.com/auth0/auth0-cli)
[![Ask DeepWiki](https://deepwiki.com/badge.svg)](https://deepwiki.com/auth0/auth0-cli)

</div>

---

> [!WARNING]
> This is a **beta release** of the Auth0 CLI and is not yet generally available. Features and behavior may change before the final release.

> [!WARNING]
> The beta release does not fully support the interactive **device authorization** login flow (`auth0 login` as a user). We recommend authenticating with **machine-to-machine (M2M)** client credentials while using the beta. See [Authenticating to Your Tenant](#authenticating-to-your-tenant) for details.

Build, manage and test your [Auth0](https://auth0.com/) integrations from the command line.

![demo](./demo.gif)

## Highlights

- **🧪 Test your universal login flow:** Emulate your end users' login experience by running `auth0 test login`.
- **🔍 Troubleshoot in real-time:** Inspect the events of your Auth0 integration as they happen with the `auth0 logs tail` command.
- **🔁 Simplify repetitive tasks:** Create, update, list and delete your Auth0 resources directly from the terminal.

## Table of Contents

- [Installation](#installation)
- [Authenticating to Your Tenant](#authenticating-to-your-tenant)
- [Available Commands](#available-commands)
- [Customization](#customization)
- [Agent Integration](#agent-integration)
- [Usage Analytics](#usage-analytics-disclosure)

## Installation

### Linux and macOS

Install via [Homebrew](https://brew.sh/):

```bash
brew tap auth0/auth0-cli && brew install auth0-beta
```

> [!NOTE]
> The `auth0-beta` formula installs the beta build as the `auth0` binary. Run it with `auth0` once installed.

Install via [cURL](https://curl.se/):

1. Download the binary. It will be placed in `./auth0`:
  ```bash
  curl -sSfL https://raw.githubusercontent.com/auth0/auth0-cli/beta/install.sh | sh -s -- -b .
  ```
2. Optionally, if you want to be able to run the binary from any directory, make sure you move it to a place in your $PATH:
  ```bash
  sudo mv ./auth0 /usr/local/bin
  ```
  > [!TIP]
  > On macOS, depending on the state of your current development environment you may have to first create the directory with `sudo mkdir -p /usr/local/bin` in order for the above command to work. Alternatively, you can move it to a directory of your choice and then add that directory to your $PATH instead.

### Windows

Install via [Scoop](https://scoop.sh/):

```bash
scoop bucket add auth0 https://github.com/auth0/scoop-auth0-cli.git
```

> [!NOTE]
> The `auth0-beta` manifest installs the beta build as the `auth0` binary. Run it with `auth0` once installed.

Install via [Powershell](https://learn.microsoft.com/en-us/powershell/):

1. Fetch the latest beta release information with the following commands:
  ```powershell
  $latestRelease = (Invoke-RestMethod -Uri "https://api.github.com/repos/auth0/auth0-cli/releases") | Where-Object { $_.prerelease -eq $true } | Select-Object -First 1
  $latestVersion = $latestRelease.tag_name
  $version = $latestVersion -replace "^v"
  ```
2. Download the binary to the current folder:
  ```powershell
  Invoke-WebRequest -Uri "https://github.com/auth0/auth0-cli/releases/download/${latestVersion}/auth0-cli_${version}_Windows_x86_64.zip" -OutFile ".\auth0.zip"
  Expand-Archive ".\auth0.zip" .\
  ```
3. To be able to run the binary from any directory, make sure you add it to your $PATH. This can be done through Powershell by entering the following command:
  ```powershell
  [System.Environment]::SetEnvironmentVariable('PATH', $Env:PATH + ";${pwd}")
  ```
  Alternatively, follow the instructions in the Manual section below. Learn more about [environment variables in Powershell](https://learn.microsoft.com/en-us/powershell/module/microsoft.powershell.core/about/about_environment_variables?view=powershell-7.4)

### Go

Install via [Go](https://go.dev/):

```bash
# Make sure your $GOPATH/bin is exported on your $PATH
# to be able to run the binary from any directory.
# Replace <beta-tag> with the latest beta release tag (e.g. v1.33.0-beta.1).
# See https://github.com/auth0/auth0-cli/releases for available tags.
go install github.com/auth0/auth0-cli/cmd/auth0@<beta-tag>
```

### Manual

1. Download the appropriate binary for your environment from the [releases page](https://github.com/auth0/auth0-cli/releases) — select the most recent pre-release
2. Extract the archive
   - **macOS**: `$ tar -xf auth0-cli_{version}_Darwin_{architecture}.tar.gz`
   - **Linux**: `$ tar -xf auth0-cli_{version}_Linux_{architecture}.tar.gz`
   - **Windows**: Extract `auth0-cli_{version}_Windows_{architecture}.zip` using your preferred method for working with compressed files.
3. Make sure that the `PATH` and `HOME` environment variables include the folder where the binary was extracted.
   - **macOS/Linux**:
     1. Open your shell configuration file (for example, ~/.bashrc for bash, ~/.zshrc for zsh) and ensure the following variables `PATH` and `HOME` are set correctly:
    
       ```bash
       export PATH=$PATH:/path/to/extracted/auth0/cli/folder
       export HOME=/path/to/home/directory
       ```

     2. After editing the file, run source ~/.bashrc or source ~/.zshrc (depending on your shell) to apply the changes.

   - **Windows**:
     1. Open the Start Menu, search for "Environment Variables", and select "Edit the system environment variables".
     2. In the System Properties window, click on the "Environment Variables" button.
     3. Under "User variables", select Path and click "Edit". Add the path to the directory where you extracted the auth0.exe file.
     4. Click 'OK' to close the Edit environment variable dialog and return to the Environment Variables dialog.
     5. Click "New" to add a new HOME variable, and set it to your home directory path.
     6. Click "OK" to apply the changes.
     7. Close any existing Powershell or Command Prompt windows, and re-open your terminal in order to load the new environment variables you've just finished creating.

4. Run `auth0`

> [!TIP]
> Autocompletion instructions for supported platforms available by running `auth0 completion -h`

### Installing the Beta

<details>
<summary>Want to try pre-release features? Install the beta build here.</summary>

<br>

> [!WARNING]
> This is a **beta release** of the Auth0 CLI and is not yet generally available. Features and behavior may change before the final release.

> [!WARNING]
> The beta release does not fully support the interactive **device authorization** login flow (`auth0 login` as a user). We recommend authenticating with **machine-to-machine (M2M)** client credentials while using the beta. See [Authenticating to Your Tenant](#authenticating-to-your-tenant) for details.

#### Linux and macOS

Install via [Homebrew](https://brew.sh/):

```bash
brew tap auth0/auth0-cli && brew install auth0-beta
```

> [!NOTE]
> The `auth0-beta` formula installs the beta build as the `auth0` binary. Run it with `auth0` once installed.

Install via [cURL](https://curl.se/):

1. Download the binary. It will be placed in `./auth0`:
  ```bash
  curl -sSfL https://raw.githubusercontent.com/auth0/auth0-cli/beta/install.sh | sh -s -- -b .
  ```
2. Optionally, if you want to be able to run the binary from any directory, make sure you move it to a place in your $PATH:
  ```bash
  sudo mv ./auth0 /usr/local/bin
  ```

#### Windows

Install via [Scoop](https://scoop.sh/):

```bash
scoop bucket add auth0 https://github.com/auth0/scoop-auth0-cli.git
scoop install auth0-beta
```

> [!NOTE]
> The `auth0-beta` manifest installs the beta build as the `auth0` binary. Run it with `auth0` once installed.

Install via [Powershell](https://learn.microsoft.com/en-us/powershell/):

1. Fetch the latest beta release information with the following commands:
  ```powershell
  $latestRelease = (Invoke-RestMethod -Uri "https://api.github.com/repos/auth0/auth0-cli/releases") | Where-Object { $_.prerelease -eq $true } | Select-Object -First 1
  $latestVersion = $latestRelease.tag_name
  $version = $latestVersion -replace "^v"
  ```
2. Download the binary to the current folder:
  ```powershell
  Invoke-WebRequest -Uri "https://github.com/auth0/auth0-cli/releases/download/${latestVersion}/auth0-cli_${version}_Windows_x86_64.zip" -OutFile ".\auth0.zip"
  Expand-Archive ".\auth0.zip" .\
  ```

#### Go

Install via [Go](https://go.dev/):

```bash
# Make sure your $GOPATH/bin is exported on your $PATH
# to be able to run the binary from any directory.

# Latest beta code (tip of the beta branch):
go install github.com/auth0/auth0-cli/cmd/auth0@beta

# Or a specific published beta release (reproducible):
# See https://github.com/auth0/auth0-cli/releases for available tags.
go install github.com/auth0/auth0-cli/cmd/auth0@v1.33.0-beta.0
```

> [!NOTE]
> Do not use `@latest` for the beta. Go's `@latest` skips pre-release versions, so it always resolves to the stable release instead of a beta.

#### Manual

1. Download the appropriate binary for your environment from the [releases page](https://github.com/auth0/auth0-cli/releases) — select the most recent pre-release.
2. Follow the same extraction and `PATH`/`HOME` setup steps described in the [Manual](#manual) installation section above.

</details>

## Authenticating to Your Tenant

Authenticating to your Auth0 tenant is required for most functions of the CLI. It can be initiated by running:

```bash
auth0 login
```

There are two ways to authenticate:

- **As a user** - Recommended when invoking on a personal machine or other interactive environment. Facilitated by [device authorization](https://auth0.com/docs/get-started/authentication-and-authorization-flow/device-authorization-flow) flow and cannot be used for private cloud tenants.
- **As a machine** - Recommended when running on a server or non-interactive environments (ex: CI, authenticating to a **private cloud**).  Facilitated by [client credentials](https://auth0.com/docs/get-started/authentication-and-authorization-flow/client-credentials-flow) flow. Flags available for bypassing interactive shell.

> **Warning**
> Authenticating as a user is not supported for **private cloud** tenants. 
> Instead, those users should authenticate with client credentials.
> Refer command below:

```bash
auth0 login --domain <domain> --client-id <client-id> --client-secret <client-secret>
auth0 login --domain <domain> --client-id <client-id> --client-assertion-private-key <path-to-private-key / private-key> --client-assertion-signing-alg <signing-algorithm>
```

### Extra scopes for `auth0 agents` and `auth0 poppy doctor`

`auth0 poppy setup` and `config` work with the default login scopes. The `auth0 agents` commands and the `auth0 poppy doctor` checks that read the agents registered in your tenant also need the `read:agents` scope. `auth0 agents register` and `unregister` also need `create:agents` and `delete:agents`. These scopes are not requested by default because Agent as Principal is still in limited early access. If your tenant has it, log in again with them:

```bash
auth0 login --scopes read:agents,create:agents,delete:agents,read:client_credentials
```

The option `auth0 poppy setup --always-issue-refresh-tokens`, which adds a post-login Action, needs the `read:actions`, `create:actions` and `update:actions` scopes (a dry run only needs `read:actions`). Setup prints the same `auth0 login --scopes ...` command when one is missing.

`auth0 agents list` and `show` also report each agent's application, its metadata status and the APIs it has grants on. They read these with the `read:clients` and `read:client_grants` scopes, and `show` also uses `read:client_credentials` to compare the stored keys. With `--poppy` they report only the grants on Poppy APIs, which also needs the `read:resource_servers` scope. When a scope is missing they still work: a value they cannot read shows as `unknown` (`null` in JSON, with the field named in `unknown_fields`), and they print one warning with the `auth0 login --scopes ...` command to run.

If a scope is missing, `auth0 agents register` and `unregister` stop before changing anything and print the exact `auth0 login --scopes ...` command to run. The doctor skips the checks that need it and prints the same command. When you are logged in with client credentials (a machine-to-machine application), `auth0 login --scopes` does not apply, so `auth0 poppy setup`, `config`, `agents register` and `unregister` instead say to add the scope to the application's grant on the Auth0 Management API and log in again.

### Re-authentication

When your access token expires, the CLI will prompt you to confirm whether to continue with your default tenant or select a different one:

```
Continue login with default tenant 'your-tenant.auth0.com'? [y/N]
```

Select **y** to proceed with your default tenant, or **N** to choose a different tenant.

> **Note:**
> Using the CLI will consume Management API rate limits according to the subscription plan. Ref [Rate limit Policy](https://auth0.com/docs/troubleshoot/customer-support/operational-policies/rate-limit-policy)

## Available Commands

- [auth0 actions](https://auth0.github.io/auth0-cli/auth0_actions.html) - Manage resources for actions
- [auth0 agents](https://auth0.github.io/auth0-cli/auth0_agents.html) - Manage agents (Early Access)
- [auth0 api](https://auth0.github.io/auth0-cli/auth0_api.html) - Makes an authenticated HTTP request to the Auth0 Management API
- [auth0 apis](https://auth0.github.io/auth0-cli/auth0_apis.html) - Manage resources for APIs
- [auth0 apps](https://auth0.github.io/auth0-cli/auth0_apps.html) - Manage resources for applications
- [auth0 client-grants](https://auth0.github.io/auth0-cli/auth0_client-grants.html) - Manage client grants
- [auth0 completion](https://auth0.github.io/auth0-cli/auth0_completion.html) - Setup autocomplete features for this CLI on your terminal
- [auth0 connections](https://auth0.github.io/auth0-cli/auth0_connections.html) - Manage resources for connections
- [auth0 docs](https://auth0.github.io/auth0-cli/auth0_docs.html) - Search the Auth0 documentation
- [auth0 domains](https://auth0.github.io/auth0-cli/auth0_domains.html) - Manage custom domains
- [auth0 email](https://auth0.github.io/auth0-cli/auth0_email.html) - Manage email settings
- [auth0 experimentation](https://auth0.github.io/auth0-cli/auth0_experimentation.html) - Manage Experiment Center resources
- [auth0 flows](https://auth0.github.io/auth0-cli/auth0_flows.html) - Manage Flows
- [auth0 forms](https://auth0.github.io/auth0-cli/auth0_forms.html) - Manage Forms
- [auth0 guardian](https://auth0.github.io/auth0-cli/auth0_guardian.html) - Manage multi-factor authentication (Guardian)
- [auth0 login](https://auth0.github.io/auth0-cli/auth0_login.html) - Authenticate the Auth0 CLI
- [auth0 logout](https://auth0.github.io/auth0-cli/auth0_logout.html) - Log out of a tenant's session
- [auth0 logs](https://auth0.github.io/auth0-cli/auth0_logs.html) - View tenant logs
- [auth0 mcp](https://auth0.github.io/auth0-cli/auth0_mcp.html) - Configure Auth0 for MCP servers
- [auth0 orgs](https://auth0.github.io/auth0-cli/auth0_orgs.html) - Manage resources for organizations
- [auth0 poppy](https://auth0.github.io/auth0-cli/auth0_poppy.html) - (Experimental) Prepare your company for personal agents with the Personal Agent Protocol (Poppy)
- [auth0 protection](https://auth0.github.io/auth0-cli/auth0_protection.html) - Manage resources for attack protection
- [auth0 quickstarts](https://auth0.github.io/auth0-cli/auth0_quickstarts.html) - Quickstart support for getting bootstrapped
- [auth0 refresh-tokens](https://auth0.github.io/auth0-cli/auth0_refresh-tokens.html) - Manage resources for refresh tokens
- [auth0 roles](https://auth0.github.io/auth0-cli/auth0_roles.html) - Manage resources for roles
- [auth0 rules](https://auth0.github.io/auth0-cli/auth0_rules.html) - Manage resources for rules
- [auth0 sessions](https://auth0.github.io/auth0-cli/auth0_sessions.html) - Manage resources for sessions
- [auth0 tenants](https://auth0.github.io/auth0-cli/auth0_tenants.html) - Manage configured tenants
- [auth0 test](https://auth0.github.io/auth0-cli/auth0_test.html) - Try your Universal Login box or get a token
- [auth0 terraform generate](https://auth0.github.io/auth0-cli/auth0_terraform_generate.html) - Generate terraform configuration for your Auth0 Tenant
- [auth0 universal-login](https://auth0.github.io/auth0-cli/auth0_universal-login.html) - Manage the Universal Login experience
- [auth0 users](https://auth0.github.io/auth0-cli/auth0_users.html) - Manage resources for users

## Customization

The default text editor is `vim` on Linux/macOS and `notepad` on Windows. To change that for editing templates, rules, and actions, set the environment variable `EDITOR` to your
preferred editor. If choosing a non-terminal editor, ensure that the command starts the editor and waits for the files to be closed before returning.

### Examples:
#### Linux / macOS

```shell
# Uses vscode with the --wait flag.
export EDITOR="code --wait"

# Uses sublime text with the --wait flag.
export EDITOR="subl --wait"

# Uses nano, a terminal based editor.
export EDITOR="nano"

# Uses vim, a terminal based editor.
export EDITOR="vim"
```

#### Windows

```powershell
# PowerShell (current session):
$env:EDITOR = "code --wait"
$env:EDITOR = 'subl --wait'
$env:EDITOR = 'notepad'
$env:EDITOR = '"C:\Path To\executable++.exe" --wait'
# PowerShell (persistent, across sessions):
[System.Environment]::SetEnvironmentVariable("EDITOR", "code --wait", "User")
```

```cmd
REM Command Prompt (current session):
set EDITOR=code --wait
set EDITOR=subl --wait
set EDITOR=notepad
set EDITOR="C:\Path To\executable++.exe" --wait
REM Command Prompt (persistent, across sessions):
setx EDITOR "code --wait"
```

## Agent Integration

CLI guidance for AI agents (Claude Code, Cursor, OpenClaw, etc.) ships as part of the [AgentSkills-compatible](https://agentskills.io/) `auth0` skill in the [Auth0 Agent Skills](https://github.com/auth0/agent-skills) repository. The `auth0` skill routes across all Auth0 SDKs, features, and tooling — including this CLI.

### Install via Auth0 Agent Skills (Recommended)

**Claude Code (official plugins marketplace):**

```
/plugin install auth0@claude-plugins-official
```

From the terminal (no session needed):

```bash
claude plugin install auth0@claude-plugins-official
```

**Any agent (Skills CLI):**

The [Skills CLI](https://github.com/vercel-labs/skills) works with Claude Code, Cursor, Copilot, Codex, and [40+ other agents](https://agentskills.io/clients):

```bash
npx skills add auth0/agent-skills
```

Target specific agents with `--agent`:

```bash
npx skills add auth0/agent-skills --agent claude-code cursor
```

**Manual installation (Claude Code, OpenClaw):**

```bash
git clone https://github.com/auth0/agent-skills.git

# Claude Code
cp -r agent-skills/plugins/auth0/skills/auth0 ~/.claude/skills/

# OpenClaw
cp -r agent-skills/plugins/auth0/skills/auth0 ~/.openclaw/skills/
```

> **Note:** The `auth0` binary must be installed and available on your `$PATH` for agents to use the CLI guidance in this skill.

### Agent Mode

For AI agents and automation, **agent mode** makes output machine-friendly: structured JSON, no interactive prompts, and no color codes.

- **Env var:** `AUTH0_AGENT_MODE=true`
- **Flag:** `--agent-mode`
- **Auto-enabled** when a known agent (Claude Code, Cursor, Codex, Gemini, etc.) is detected.

Precedence: `--agent-mode` flag > `AUTH0_AGENT_MODE` env var > auto-detection (set `--agent-mode=false` to opt out). Destructive commands still require `--force`; without it (and with prompts disabled) they fail with an error rather than proceeding.

**Authentication in agent mode:** Machine login with M2M client credentials is recommended because it needs no browser and completes without a human:

```bash
auth0 login --domain <domain> --client-id <client-id> --client-secret <client-secret>
```

If you run `auth0 login` without credentials, the CLI falls back to user login. It cannot open a browser for you, so instead it emits the device verification URL and code as a JSON object on stdout, then waits while a person opens the link and approves it:

```json
{"verification_uri":"https://your-tenant.auth0.com/activate?user_code=ABCD-EFGH","user_code":"ABCD-EFGH","expires_in":900,"interval":5}
```

An agent can surface that link and code to a human to complete the login. Once approved, the command emits a final `{"logged_in":true,"tenant":"...","domain":"..."}` object and stores the credentials as usual. In agent mode the newly authenticated tenant also becomes the default automatically, because there is no human to answer the usual change-default prompt.

When you authenticate as a user, the login response also tells you how long the session is good for. In agent mode the final JSON object carries an `expires_at` timestamp (RFC 3339), and the human-readable output prints a matching "This session is valid until ..." line. Once that time passes, calls fail with an `auth` error whose reason is `session_expired`, and the tenant needs to log in again. Machine login with client credentials does not have this problem, because the CLI exchanges credentials for a fresh token whenever the stored one expires.

### Authentication without the keychain or a writable config (sandboxes and CI)

> [!IMPORTANT]
> This mode removes the keychain and config-file requirements only. It does **not** bypass network isolation. The CLI still has to reach the Auth0 Management API over the network, so if your sandbox also blocks outbound network access, no form of authentication will make the calls succeed from inside it. In that case, run the `auth0` command outside the sandbox (or in an environment that has network access), where a normal login works.

By default the CLI stores your access token in the operating system keychain and writes tenant details to a config file on disk. Some environments block both, for example the read-only, network-isolated sandboxes that coding agents run in. In those environments a normal `auth0 login` cannot save anything, and a later command that tries to read the token back reports an `auth` error. The reason is `stored_token_unavailable` when the keychain cannot be read, or `config_not_writable` when the config file cannot be written. Both errors explain what happened and point you at the escape hatch below.

For these environments the CLI supports an opt-in, non-persistent authentication mode that reads credentials straight from environment variables and never touches the keychain or the config file. Enable it by setting:

```bash
export AUTH0_CLI_AUTH_MODE=env
```

With that set, provide credentials in one of two ways:

- **A pre-minted Management API token.** Set `AUTH0_DOMAIN` to your tenant domain (for example `tenant.us.auth0.com`) and `AUTH0_API_TOKEN` to a valid Management API access token. The CLI uses the token as-is, so it keeps whatever identity minted it.

```bash
export AUTH0_CLI_AUTH_MODE=env
export AUTH0_DOMAIN=tenant.us.auth0.com
export AUTH0_API_TOKEN=<management-api-token>
```

- **Machine (M2M) client credentials.** Set `AUTH0_DOMAIN`, `AUTH0_CLIENT_ID`, and `AUTH0_CLIENT_SECRET`, and the CLI exchanges them for an access token in memory for the duration of the command.

```bash
export AUTH0_CLI_AUTH_MODE=env
export AUTH0_DOMAIN=tenant.us.auth0.com
export AUTH0_CLIENT_ID=<client-id>
export AUTH0_CLIENT_SECRET=<client-secret>
```

Because this mode never persists anything, the M2M path exchanges your client credentials for a brand new access token on **every** command invocation. That is correct and safe, but in a sandbox where an agent runs many commands it means a token request per call, which adds latency and consumes tenant rate limits. If you expect a lot of calls, the better pattern is to mint a token once yourself and pass it through `AUTH0_API_TOKEN` instead of the client credentials, so the CLI reuses the same token across calls:

```bash
# Mint one token up front (outside the sandbox, where you have network access).
export AUTH0_API_TOKEN=$(curl -s --request POST \
  --url "https://tenant.us.auth0.com/oauth/token" \
  --header 'content-type: application/json' \
  --data '{
    "client_id": "<client-id>",
    "client_secret": "<client-secret>",
    "audience": "https://tenant.us.auth0.com/api/v2/",
    "grant_type": "client_credentials"
  }' | jq -r .access_token)
# Then run the agent with AUTH0_CLI_AUTH_MODE=env and AUTH0_API_TOKEN set.
```

Just remember that a minted token expires, so refresh it and update `AUTH0_API_TOKEN` before it does. If minting and rotating a token is impractical, the alternative is to relax the sandbox policy so it can run the `auth0` CLI directly (allowing at least the read-only commands you need), rather than working around the keychain at all.

This mode is deliberately explicit. The CLI only reads these variables when `AUTH0_CLI_AUTH_MODE=env` is set, because the same `AUTH0_*` variables are also used by the Terraform provider and the sample apps this CLI scaffolds, and their mere presence must never silently replace a saved login or switch you to a different tenant. The CLI itself writes nothing to disk or the keychain in this mode; it only reads these variables. Note, though, that an exported variable lives in the parent shell or agent environment for as long as that environment does, which is beyond the single command. If that is a concern, scope the variables to a single invocation (for example prefix them on the command line rather than `export`ing them) and unset them when you are done.

In this mode the tenant is fixed by `AUTH0_DOMAIN`. If you also pass `--tenant` and it points at a different domain, the command fails with a clear error instead of silently targeting `AUTH0_DOMAIN`, so a write can never land on the wrong tenant. Drop the flag, or set `AUTH0_DOMAIN` to the tenant you mean to target.

Keep in mind that env-based auth solves the keychain and config problem, but it does not solve network isolation. If the sandbox also blocks outbound network access, the CLI still cannot reach the Auth0 Management API from inside it. In that case, run the `auth0` command outside the sandbox (or in an environment with network access and write permissions) where a normal login can succeed.

**Commands that need a browser or editor:** a few commands are inherently interactive and cannot run in agent mode. `auth0 universal-login customize`, `auth0 universal-login templates update`, and `auth0 acul dev` open a browser or terminal editor and block on a local server, so in agent mode they fail fast with a clear error instead of hanging. Use `auth0 acul config` and `auth0 api` to manage the same configuration non-interactively.

## Usage Analytics Disclosure

Usage data points are collected during use of this CLI. This includes the CLI version, operating system, timestamp, the command executed, whether it was run by a human, a CI system, or an AI agent, and — when you're authenticated — the domain of the tenant you're operating against. Tenant domain can identify your Auth0 account and is not anonymized.

Auth0 uses this data to understand how the tool is used, to prioritize the features, enhancements and fixes that matter most to our users, and to attribute usage to a tenant for support and product purposes.

The events that count plugin runs, installs, updates and uninstalls carry only the plugin name and version, plus whether a run succeeded and a short reason code. Plugin arguments, flags, tenant names and output are never part of those events. The commands `auth0 plugin install`, `auth0 plugin update` and `auth0 plugin uninstall` also send the regular command event described above, which includes the tenant domain.

To **opt-out** of this collection, set the `AUTH0_CLI_ANALYTICS` environment variable to `false`.

## Feedback

### Contributing

We appreciate feedback and contribution to this repo! Before you get started, please see the following:

- [Auth0's general contribution guidelines](https://github.com/auth0/open-source-template/blob/master/GENERAL-CONTRIBUTING.md)
- [Auth0's code of conduct guidelines](https://github.com/auth0/open-source-template/blob/master/CODE-OF-CONDUCT.md)
- [This repo's contribution guide](https://github.com/auth0/auth0-cli/blob/beta/CONTRIBUTING.md)

### Raise an issue

To provide feedback or report a bug, please [raise an issue on our issue tracker](https://github.com/auth0/auth0-cli/issues).

### Vulnerability Reporting

Please do not report security vulnerabilities on the public GitHub issue tracker. The [Responsible Disclosure Program](https://auth0.com/responsible-disclosure-policy) details the procedure for disclosing security issues.

---

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: light)" srcset="https://cdn.auth0.com/website/sdks/logos/auth0_light_mode.png"   width="150">
    <source media="(prefers-color-scheme: dark)" srcset="https://cdn.auth0.com/website/sdks/logos//auth0_dark_mode.png" width="150">
    <img alt="Auth0 Logo" src="https://cdn.auth0.com/website/sdks/logos/auth0_light_mode.png" width="150">
  </picture>
</p>
<p align="center">Auth0 is an easy to implement, adaptable authentication and authorization platform. To learn more checkout <a href="https://auth0.com/why-auth0">Why Auth0?</a></p>
<p align="center">
This project is licensed under the MIT license. See the <a href="https://github.com/auth0/auth0-cli/blob/beta/LICENSE"> LICENSE</a> file for more info.</p>
