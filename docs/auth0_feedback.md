---
layout: default
has_toc: false
---
# auth0 feedback

Send structured feedback about the Auth0 CLI to the Auth0 team.

Built for AI agents as well as people: if a command failed unexpectedly, its output was confusing, a capability you needed was missing, or the docs misled you, say so here.

Never include secrets, tokens, passwords, or personal data. Before anything is sent, the CLI redacts common patterns (emails, JWTs, bearer tokens, API keys, client secrets, IP addresses, phone numbers, card numbers, home-directory paths and URL query strings) and reports what it removed. Use '--dry-run' to see the exact payload without sending it.

Requires an authenticated tenant (run 'auth0 login' first). Feedback is attributed to that tenant so the Auth0 team can follow up; anonymous feedback is not accepted.

Feedback is sent through the CLI's usage analytics and respects the same opt-out: it is disabled when AUTH0_CLI_ANALYTICS=false.

## Usage
```
auth0 feedback [flags]
```

## Examples

```
  auth0 feedback --kind bug --impact blocked --command "apps create" --error-code validation \
    --message "apps create --data rejected a valid callbacks array; expected it to accept a list of URLs"
  auth0 feedback -k missing-feature -m "No way to list which tenant a client ID belongs to"
  auth0 feedback -k confusing -c "logs tail" -m "Unclear whether --filter uses Lucene syntax" --dry-run
  auth0 feedback -k praise -m "The --schema flag made building --data payloads easy" --json
```


## Flags

```
  -c, --command string        The CLI command the feedback is about, for example "apps create". Only the command path is kept; arguments and flag values are dropped.
      --dry-run               Print exactly what would be sent, after redaction, without sending it.
      --error-code string     The "code" from the JSON error envelope, if the feedback is about a failure: usage, auth, validation, not_found, conflict, rate_limit, api, network, unknown.
      --error-reason string   The "reason" from the JSON error envelope, if present (for example "missing_scopes").
      --impact string         How much the problem affected your task: blocked, workaround, minor.
      --json                  Output in json format.
      --json-compact          Output in compact json format.
  -k, --kind string           Category of the feedback: bug, confusing, missing-feature, docs, praise, other.
  -m, --message string        What you were trying to do, what you expected, and what happened (10-1000 characters). Do not include secrets, tokens, or personal data; common patterns are redacted before sending.
      --trigger string        What prompted this feedback: manual, error, help, skill. (default "manual")
```


## Inherited Flags

```
      --agent-mode      Output JSON, disable prompts and colors. Auto-enabled for AI agents; set AUTH0_AGENT_MODE=false to disable.
      --debug           Enable debug mode.
      --no-color        Disable colors.
      --no-input        Disable interactivity.
      --tenant string   Specific tenant to use.
```


