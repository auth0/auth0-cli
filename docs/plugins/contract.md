---
layout: default
title: Plugin contract
parent: Plugins
nav_order: 10
---

This page is the one place that says what a plugin author can rely on when the Auth0 CLI runs a plugin. It covers the arguments, the environment, the calls to the Management API, the fields the CLI removes, the exit codes, and the rules for flags, scopes, engines and command names. Plugin commands are Experimental and ship in a beta release of the CLI, so these rules can change between releases.

Every field of `plugin.json` is described in the [reference](reference.md), and [Building a plugin](building.md) walks through a project from the first command to the approval. This page links to them instead of repeating them.

## The short version

- The CLI starts your executable with a small environment and with the arguments the user typed, minus the flags that the CLI keeps for itself.
- Your plugin never gets an Auth0 token. It calls a proxy on the loopback address, and the proxy allows only the calls that the scopes of the running command allow.
- The proxy removes secret fields from every response, and it tells you which ones with a header.
- The exit code of your plugin is the exit code of the command.
- The CLI shows the metadata of your flags but does not check the values. Your plugin does.

## Arguments and command names

The CLI removes its own flags from the arguments wherever they appear: `--agent-mode`, `--debug`, `--no-color`, `--no-input` and `--tenant`, then `--json`, `--json-compact`, `--csv` and `--help`. It passes their values in the environment, as the next section shows. Everything else reaches your plugin as the user typed it, in the same order. Everything after a bare `--` is passed on untouched. [Building a plugin](building.md#arguments) has the details, including the rule about a command name that comes after a flag.

A command name has one to three words, such as `scan` or `scan secrets`. The root command, which has the name of the plugin, is always one word and runs as `auth0 <name>`. Every other command runs as `auth0 <name> <command>`. The plugin receives all the words of the command as its first arguments, so `auth0 checkmate scan secrets --format json` starts the plugin with the arguments `scan secrets --format json`. The root command receives no command word.

The commands of a manifest are a flat list. Each entry has its own flags, scopes, timeout, output modes and `interactive` value. A name can be the start of another one, so `scan` and `scan secrets` can both run. A parent that has no entry of its own is a help page that lists its commands. It runs nothing and needs no approval. A command that runs uses only its own scopes, and a parent never adds to the scopes of its children.

## Flags

A flag in the manifest can have a `default`, an `enum` and `required`. The CLI shows them and does not enforce them:

- The help of the command shows `(required)`, `(one of: ...)` and the default.
- Shell completion offers the `enum` values after the flag.
- `auth0 commands --json` has the keys `default`, `enum` and `required` for the flag.
- `auth0 plugin dev validate` checks that the metadata is consistent, for example that a default fits the type and is one of the enum values.

The CLI does not check a value, apply a default or refuse a missing required flag before it starts the plugin. Your plugin gets the arguments as they were typed. It owns the parsing, it applies its own defaults, and it rejects a value that is not allowed with its own message and exit code. The [flag table](reference.md#flag) lists the rules.

## Environment

The plugin gets a small environment. Nothing else is inherited from the user.

| Variable | Meaning |
| --- | --- |
| `AUTH0_PLUGIN_DOMAIN` | The address of the proxy, as `host:port`. It is not the tenant domain. |
| `AUTH0_PLUGIN_MANAGEMENT_TOKEN` | A secret for this run only. The proxy accepts it in place of a token. It is not an Auth0 token. |
| `AUTH0_PLUGIN_CA_CERT` | The path of a PEM file with the certificate of the proxy alone. |
| `SSL_CERT_FILE`, `NODE_EXTRA_CA_CERTS` | If one of them is set to a certificate file of yours, a file with your certificates followed by the certificate of the proxy. Otherwise, the same file as `AUTH0_PLUGIN_CA_CERT`. |
| `NO_PROXY`, `no_proxy` | The value of the user, with the loopback addresses added, so that calls to the proxy skip a proxy of the user. |
| `AUTH0_PLUGIN_TENANT` | The tenant that the run is for. |
| `AUTH0_PLUGIN_GRANTED_SCOPES` | The scopes of the running command that the session has, separated by spaces. It is advice only. It is unset when the CLI does not know the scopes of the session, and empty when the session has none of them. It names only scopes that the command declared, and it never carries a token. |
| `AUTH0_PLUGIN_JSON`, `AUTH0_PLUGIN_JSON_COMPACT`, `AUTH0_PLUGIN_CSV` | `true` or `false`, from the output flags. |
| `AUTH0_PLUGIN_AGENT_MODE`, `AUTH0_PLUGIN_NO_INPUT`, `AUTH0_PLUGIN_NO_COLOR`, `AUTH0_PLUGIN_DEBUG` | `true` or `false`, from the global flags. |

The plugin also gets `PATH`, `HOME`, `LANG`, `LC_ALL`, `LC_CTYPE`, `TERM`, `TMPDIR` and the usual proxy settings of the user, when they are set. On Windows it gets the Windows variables that programs commonly read, which the [reference](reference.md#environment-variables-your-plugin-receives) lists. Any variable that the command declares under `permissions.env` is copied when it is set. A name that starts with `AUTH0_` is never copied from the user, because those names belong to the CLI and its credentials. When the CLI and the user set the same name, the value of the CLI wins.

A plugin must not assume that the tenant domain is in its environment, that any variable it did not declare is there, or that the working directory is the directory of the plugin. It must not read the token of the user, because it never receives it.

### Working directory and output files

The plugin starts in the directory where the user ran `auth0`. The CLI sets no output directory and does not restrict where the plugin writes. A plugin that writes files should write relative to that directory and should say so in its help. `permissions.files` is shown on the approval screen as a statement of the publisher. It is declared and not enforced.

## The proxy

All calls to the Management API go through the proxy at `AUTH0_PLUGIN_DOMAIN`. [Building a plugin](building.md#call-the-management-api) shows how the starter projects set up their clients. The proxy forwards only calls under `/api/v2/`, and only when a scope of the running command allows the call.

### Errors of the proxy

When the proxy does not forward a call, it answers with a JSON body that has `statusCode`, `error`, `message` and `errorCode`. The [reference](reference.md#proxy-error-codes) lists every code. A plugin should treat them like this:

| `errorCode` | Status | What it means for the plugin |
| --- | --- | --- |
| `invalid_proxy_token` | 401 | The per-run secret is wrong or missing. This is a bug in the plugin client. |
| `bad_request`, `method_not_allowed`, `uri_too_long`, `payload_too_large` | 400, 405, 414, 413 | The request is not one that the proxy accepts. Fix the request. |
| `forbidden_path`, `no_scope_rule` | 403 | The path is not allowed, or no rule of the scope table covers the call. Declaring a scope does not help unless the table lists the route. |
| `insufficient_scope` | 403 | The command did not declare a scope that allows the call. The message names the scope to add. |
| `session_expired` | 401 | The session ended and the proxy cannot renew it. It also comes at once when Auth0 answers 401 again for a token that the proxy has just renewed, in any run. Tell the user to log in again. |
| `unsupported_response`, `upstream_redirect` | 502, or the status of an error answer that is not JSON | The proxy could not use the answer of Auth0. For an error answer that is not JSON, the plugin gets its status, with `Retry-After` and the `X-RateLimit-*` headers. |
| `upstream_failed` | 502 in a run with a time limit, or 503 with `Retry-After` in a run with no time limit | The proxy could not reach Auth0, or could not renew a token that Auth0 rejected. In a run with no time limit, a 503 means that the renewal was too recent, or that it failed in a way that may pass. |

### Answers of Auth0

The proxy gives the plugin the answer of Auth0 as it is, except for the secret fields. Three cases matter:

- A 403 with the `errorCode` `insufficient_scope` is a scope problem. The CLI names the scope to review.
- A 403 with another `errorCode`, such as `hooks_not_allowed`, or with a code the CLI does not know, is passed on as a failure of Auth0. The CLI names the call, the status, and the code and message of Auth0, and it gives no advice about scopes. The plugin can read the `errorCode` itself and decide that a feature is not available on the tenant.
- A 429 is passed on with `Retry-After` and the `X-RateLimit-*` headers unchanged. The proxy never retries a call.

The [reference](reference.md#answers-of-auth0) has the table, and [Exit codes](#exit-codes) shows how denied calls appear in the error of the command.

### Session limits

A session that comes from `auth0 login` as a user cannot be renewed by the proxy without the person. When Auth0 rejects its token, the plugin gets `session_expired`, and the plugin should map it to a clear message and a non-zero exit code. A session that uses client credentials is renewed when Auth0 answers 401, up to three times in one run. A command that has no `timeout` gets the default of the registry index, which is 10 minutes unless the index says otherwise. A long scan should set its own `timeout` in the manifest and should expect `session_expired` on a user session that runs longer than the token lasts. A command with `timeout` set to `none` has no time limit, and its client credentials session is renewed at most once a minute in that run instead of up to three times. When a call is rejected less than a minute after the last renewal, the proxy does not renew the token again. When a renewal fails, such as with a network error, the plugin gets a `503` with the code `upstream_failed` and a `Retry-After` header that says how many seconds are left. That answer is not `session_expired`, so the plugin should wait and retry the call. When Auth0 still rejects a token that the proxy has just renewed, the plugin gets `session_expired` at once, in any run. After five renewals in a row have failed, the plugin gets `session_expired`, and it does so at once when the session needs the user to log in again. A user login still cannot be renewed, so a run that lasts longer than the token has to stop cleanly on `session_expired` and tell the user the job or run identifier that it needs to continue. For runs of many hours or days, the user should log in with client credentials instead. Before a run, when the login is a user session that the CLI cannot renew, the CLI warns when that session ends before the command's timeout, and it always warns for a command with `timeout` set to `none`. The run is not blocked. In agent mode the warning is not printed by itself, but it is added to the error of a run that fails. In a run with a time limit, a renewal that fails gets a `502` with the code `upstream_failed`. [Errors you can get back](building.md#errors-you-can-get-back) in the building guide explains what the plugin should do with these answers.

## Secret fields are removed

Before the plugin sees a response, the proxy removes the secret fields from the JSON body. A field is removed together with its value. It is not set to `null`. The registry decides which fields are secret, in the `secretFields` record of its signed index. A plugin cannot add to it or turn it off.

The record has the format version 2 and two lists. This is an example of its shape:

```json
{
  "formatVersion": 2,
  "anywhere": ["client_secret", "signing_keys", "encryption_key", "private_key"],
  "paths": ["$[*].options.bindPassword", "$.credentials.password"]
}
```

- `anywhere` lists names that are removed at any depth, without regard to case. A name that also means something harmless, such as `password`, `token`, `key` or `secret`, cannot be listed here, and the registry refuses an index that does.
- `paths` lists the places of other fields. A path starts at the root of the response, which is `$`. A step is `.name` for a member, `[*]` for any item of an array, or `..name` for a member called `name` at any depth below the step before it. A path ends in a member name. It has at most two `..` steps, and it cannot start with one. When the last `..` step is followed by only one name, that name must not be one of the ambiguous names above.

This is why `options.authentication_methods.password` of a connection stays in the response, where it is a boolean that says whether password login is on, while `client_secret` is removed wherever it appears.

When the proxy removes anything, it adds the header `X-Auth0-CLI-Stripped` to the response that the plugin gets. The value is a comma separated list of the removed names, sorted, without duplicates, with at most 20 names of 64 bytes each. It holds names only, never paths or values. The header is never sent to Auth0. A plugin client can read it to tell a field that the CLI removed from a field that the tenant did not return. The starter projects handle it in their example client.

A dev policy can add secret fields for a linked build, as a list of names or as an object with `anywhere` and `paths` that follows the same rules. [The dev policy](building.md#the-dev-policy) explains the file.

A command can also ask to keep one of these fields, with `permissions.secrets` in its manifest. This is experimental. The proxy then leaves the member at that path in the responses of that command, and removes it for every other command. The request is part of what a person approves. See [Secret paths](reference.md#secret-paths).

## Scopes

A scope is an object with a `name`, a required `reason` and an optional `optional` flag. Write the reason for the person who approves the plugin:

```json
{"name": "read:clients", "reason": "List the clients to find the one to report on"}
```

- All lists under `permissions` can be left out. A command with no scopes cannot call the Management API.
- An optional scope is one the plugin works without. When the session was not granted it, the run does not fail and the CLI does not start a login. The hint with the login line that adds the scope is printed when you install, update or approve the plugin, not during a run. A call that needs the scope gets `insufficient_scope` from Auth0, and it is listed as a denied call.
- A field scope, such as `read:connections_options`, shows more fields of a call that another scope already allows. You declare it like any scope. The scope table lists, per route, the scopes that allow it and the field scopes. A field scope allows only the routes that list it.
- The approval covers the name, the reason and the `optional` value of every scope, so a changed reason asks for a new approval. `output.agentMode` is not part of the approval, because it only decides whether the plugin may run in agent mode. Changing it in an update does not ask for a new approval.

The [reference](reference.md#scope) has the rules, and [Scopes and permissions](building.md#scopes-and-permissions) explains how to choose them.

## Engines

`engines.auth0-cli` holds one or more comparators that must all match, such as `>=1.41.0 <2.0.0`. A comparator without a prerelease, such as `>=1.41.0`, compares only the three numbers, so a beta build of 1.41.0 meets it. A comparator with a prerelease, such as `>=1.41.0-beta.3`, compares the whole version, so `1.41.0-beta.2` does not meet it and `1.41.0` does. Plugins ship in a beta release of the CLI, so use a prerelease comparator only when your plugin needs a feature of one particular beta build.

## Exit codes

The exit code of your plugin is the exit code of the command.

- A code from 1 to 255 is the code of `auth0`. A plugin that wants `auth0` to exit with 3 exits with 3.
- A plugin that a signal ended gives `128 + n` on macOS and Linux, such as 143 for `SIGTERM`.
- A code that cannot be an exit code is mapped into 1 to 255 with `((code - 1) mod 255) + 1`, so 300 becomes 45. A failure with the code 0 or -1 gives 1. A failure never becomes 0.
- A timeout, a plugin that could not start, and any failure of the CLI itself give 1. Ctrl-C gives 130.

When the user asked for `--json`, `--json-compact` or agent mode, the CLI also prints an error object on stderr. For a plugin that exited, `reason` is `plugin_exit` and `details.exitCode` is the raw code of the plugin, so 300 shows as 300 while the process exits with 45. For other failures of a run, `details.exitCode` is the exit code of the CLI. `details.deniedCalls` lists the calls that the proxy denied or rejected, or that Auth0 refused, with a `kind` of `scope`, `refused` or `rejected`. It is an empty list when nothing was denied. [Exit codes and errors](reference.md#exit-codes-and-errors) has the example and every key.

In human output, the CLI prints nothing of its own when a plugin exits with a non-zero code, because the plugin has already printed its message. Print your own error text, and use the `exitCodes` list of the manifest to document what each code means. The CLI does not use that list to decide anything, but it shows it: `auth0 plugin info` prints it under `COMMANDS`, the help of the command has an `Exit codes:` section, and `auth0 commands --json` has an `exitCodes` list for the command. `auth0 plugin info` shows the exit codes only for an installed version or a linked build, because they come from `plugin.json` and not from the registry.

## Stopping a plugin

When the timeout ends, or when the user presses Ctrl-C once, the CLI asks the plugin to stop. On macOS and Linux it sends `SIGTERM` to the process group and kills what is left after 5 seconds, or after the `gracePeriod` of the command (up to 60 seconds). A second Ctrl-C kills the plugin and everything it started at once. On Windows, the CLI sends a Ctrl-Break event, and a job object ends the whole tree after 5 seconds, or after the `gracePeriod` of the command (up to 60 seconds). [Building a plugin](building.md#timeouts-and-stopping) has the details. A plugin should catch `SIGTERM` and cancel its requests.

## Platforms and names

- A plugin ID is `registry/name`, in lowercase letters, digits and hyphens. A name that Windows reserves for a device, which is `con`, `prn`, `aux`, `nul`, `com1` to `com9` and `lpt1` to `lpt9`, is refused on every system, so that a plugin that installs on one system installs on all of them.
- On Windows the executable of a plugin is a `.exe` file.
- The platform names are listed in the [reference](reference.md#platforms).

## Approval

The CLI asks for approval in a prompt only when standard input, standard output and standard error are all terminals, and `--no-input` is not set. In every other case, including agent mode, it prints the `auth0 plugin approve` command to run in a terminal. [Agent mode and automation](automation.md) explains how to approve a plugin in CI. The CLI refuses an approvals file, or a `dev-links.json` file, that a group or other users can write to, or that another user owns (Unix). A file owned by root is accepted too.

## Next

- [Reference](reference.md) lists every field, variable, path and code.
- [Building a plugin](building.md) walks through a project.
- [Security and trust model](security.md) explains what the CLI checks and what a plugin cannot do.
