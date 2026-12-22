---
layout: default
parent: auth0 mcp
has_toc: false
---
# auth0 mcp init

Create or reconcile everything an MCP server needs to sign users in and call your APIs on their behalf.

Reads the delegation graph from a YAML file, shows the plan, and applies it after confirmation. It enables the required tenant settings, creates or updates the MCP server and downstream APIs and their scopes, creates one confidential On-Behalf-Of client per MCP server, and grants it the declared scopes on each downstream API. The default grant for third-party clients gives every third-party client in the tenant access to the MCP scopes.

It never creates Organizations, adds members, or changes role assignments. Re-running it is safe: existing resources are only updated where they differ, and existing scopes are never removed.

On-Behalf-Of Token Exchange is on by default. If your server's token exchanges fail with "Profile not enabled for tenant", ask Auth0 to enable it for your tenant.

Without a terminal to confirm in, pass --force to apply. Use --sample to write a commented sample config file to start from.

init exits non-zero when problems it does not fix remain, such as an existing API that blocks the On-Behalf-Of exchange.

If no tool on an MCP server declares a scope, its third-party grant uses allow_all_scopes, because Auth0 rejects a grant without scopes. Until a tool declares a scope, any scope added to that API, including in the Dashboard, goes to every third-party client; re-running init then switches the grant to the declared scopes.

## Usage
```
auth0 mcp init [flags]
```

## Examples

```
  auth0 mcp init --sample
  auth0 mcp init --config auth0-mcp.yaml --dry-run
  auth0 mcp init --config auth0-mcp.yaml
  auth0 mcp init -c auth0-mcp.yaml --force --json
```


## Flags

```
  -c, --config string   Path to the YAML file that declares the MCP servers, downstream APIs and tool-to-API mappings. With --sample, the file to write (default auth0-mcp.yaml).
      --dry-run         Show the plan without changing the tenant.
      --force           Skip confirmation. With --sample, replace an existing file.
      --json            Output in json format.
      --json-compact    Output in compact json format.
      --sample          Write a commented sample config file to edit, then exit. Needs no login.
```


## Inherited Flags

```
      --agent-mode      Output JSON, disable prompts and colors. Auto-enabled for AI agents; set AUTH0_AGENT_MODE=false to disable.
      --debug           Enable debug mode.
      --no-color        Disable colors.
      --no-input        Disable interactivity.
      --tenant string   Specific tenant to use.
```


## Related Commands

- [auth0 mcp init](auth0_mcp_init.md) - Create or reconcile the Auth0 resources for MCP servers
- [auth0 mcp verify](auth0_mcp_verify.md) - Check that the tenant matches an MCP config


