---
layout: default
parent: auth0 mcp init
has_toc: false
---
# auth0 mcp init delegation

Create or reconcile everything an MCP server needs to sign users in and call your APIs on their behalf.

Reads the delegation graph from a YAML file, shows the plan, and applies it after confirmation. It enables the required tenant settings, creates or updates the MCP server and downstream APIs and their scopes, creates one confidential On-Behalf-Of client per MCP server, and grants it the declared scopes on each downstream API.

It never creates Organizations, adds members, or changes role assignments. Re-running it is safe: existing resources are only updated where they differ, and existing scopes are never removed.

## Usage
```
auth0 mcp init delegation [flags]
```

## Examples

```
  auth0 mcp init delegation --config auth0-mcp.yaml
  auth0 mcp init delegation --config auth0-mcp.yaml --dry-run
  auth0 mcp init delegation --config auth0-mcp.yaml --force
  auth0 mcp init delegation -c auth0-mcp.yaml --force --json
```


## Flags

```
  -c, --config string   Path to the YAML file that declares the MCP servers, downstream APIs and tool-to-API mappings.
      --dry-run         Show the plan without changing the tenant.
      --force           Skip confirmation.
      --json            Output in json format.
      --json-compact    Output in compact json format.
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

- [auth0 mcp init delegation](auth0_mcp_init_delegation.md) - Create or reconcile the MCP-to-API delegation path


