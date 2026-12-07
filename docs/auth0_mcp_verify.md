---
layout: default
parent: auth0 mcp
has_toc: false
---
# auth0 mcp verify

Check, without changing anything, that the tenant has everything 'auth0 mcp init' configures for the given config.

A step passes when it already matches the config, and fails when 'auth0 mcp init' would still create or update it. With --role, it also checks that each role grants the permissions users need on the MCP servers and downstream APIs.

Exits with an error when any check fails.

## Usage
```
auth0 mcp verify [flags]
```

## Examples

```
  auth0 mcp verify --config auth0-mcp.yaml
  auth0 mcp verify -c auth0-mcp.yaml --role rol_123
  auth0 mcp verify -c auth0-mcp.yaml --json
```


## Flags

```
  -c, --config string   Path to the YAML file that declares the MCP servers, downstream APIs and tool-to-API mappings. With --sample, the file to write (default auth0-mcp.yaml).
      --json            Output in json format.
      --json-compact    Output in compact json format.
      --role strings    ID of a role to check for the permissions users need on the MCP servers and downstream APIs. Repeat or comma-separate for more roles.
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


