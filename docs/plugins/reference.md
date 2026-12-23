---
layout: default
title: Reference
parent: Plugins
nav_order: 9
---

This page lists every field of `plugin.json`, the environment variables that the CLI and your plugin read, the files the CLI keeps on disk, the platform names, the reason codes and the error codes of the proxy. Use it when you need an exact name or value. The rules a plugin can rely on while it runs are collected on [Plugin contract](contract.md).

## plugin.json

The manifest is a JSON object for `apiVersion` 1. The commands `plugin dev create`, `plugin dev validate` and `plugin dev link` check it strictly: a field that the schema does not list is an error. The CLI reports a value that breaks a rule with the path of the field. The fields are listed below. A key must be written exactly as the field name, so a key that differs from a known field name only in letter case is refused.

### Top level

| Field | Required | Rules |
| --- | --- | --- |
| `$schema` | No | A string. The URL of the schema that the manifest was written against. |
| `id` | Yes | `registry/name`, in lowercase. Each part holds lowercase letters, digits and hyphens, and starts with a letter or a digit. The CLI knows one registry, `auth0`, so the ID is `auth0/<name>`. The name cannot be the name of a core command such as `apps`. |
| `version` | Yes | `MAJOR.MINOR.PATCH` with an optional prerelease after a hyphen, such as `1.2.0` or `1.2.0-beta.1`, and no leading `v`. Prerelease identifiers are separated by dots and use lowercase letters, digits and hyphens, and numeric identifiers have no leading zeros. Build metadata such as `+build.5` and uppercase letters are refused. Each of the three numbers has at most 19 digits. The whole version is at most 64 characters. A version with a prerelease is a beta, and the CLI shows it with a tag such as `[beta]`. See [Managing plugins](managing.md#beta-versions). |
| `apiVersion` | Yes | The integer `1`. |
| `description` | Yes | One line of 1 to 120 characters, with no line breaks. |
| `homepage` | No | An HTTPS URL of the home page of the plugin. |
| `owner` | Yes | An object with `team` and `bugs`. No other key is allowed. |
| `owner.team` | Yes | The team or person that owns the plugin. At least one character. |
| `owner.bugs` | Yes | An HTTPS URL where people report problems. |
| `engines` | No | An object with one key, `auth0-cli`. |
| `engines.auth0-cli` | Yes, inside `engines` | One or more comparators separated by spaces, such as `>=1.39.0 <2.0.0`. Each comparator is `>=`, `<=`, `>`, `<` or `=` followed by `MAJOR.MINOR.PATCH` and an optional prerelease such as `-beta.3`. Build metadata is not allowed. All comparators must match. A comparator without a prerelease, such as `>=1.41.0`, compares only the three numbers, so the beta build `1.41.0-beta.1` meets it. A comparator with a prerelease, such as `>=1.41.0-beta.3`, compares the whole version by semantic version precedence. For the same three numbers, a version without a prerelease is higher than one with a prerelease, so `1.41.0-beta.2` does not meet it and `1.41.0` does. A build with no version number, such as a local `dev` build, meets every constraint. |
| `platforms` | Yes | A list of at least one platform name, with no repeats. See [Platforms](#platforms). |
| `commands` | Yes | A list of at least one command. |

### Command

| Field | Required | Rules |
| --- | --- | --- |
| `name` | Yes | One to three words separated by a single space, such as `scan` or `scan secrets`. Each word is lowercase letters, digits and hyphens, and starts with a letter. A command with the name of the plugin is the root command, which is always one word, and it runs as `auth0 <name>`. Any other command runs as `auth0 <name> <command>`, so `scan secrets` runs as `auth0 <name> scan secrets`. Full names are unique within the manifest. A name can be the start of another one, so `scan` and `scan secrets` can both be commands. The list is flat, so every command keeps its own flags, permissions, timeout and output. |
| `description` | Yes | At least one character. Shown in the help of the command. |
| `flags` | No | A list of flags. See [Flag](#flag). |
| `exitCodes` | No | A list of objects with `code`, an integer from 1 to 255, and `meaning`, up to 200 characters. A code appears once per command. This is documentation for the people who run the command and read the manifest. The CLI checks the list and shows it in `auth0 plugin info` under `COMMANDS`, in an `Exit codes:` section of the help of the command, and in `auth0 commands --json`. It does not use the list to decide anything and it is not part of the approval. |
| `interactive` | No | `true` when the command needs a terminal. The default is `false`. |
| `timeout` | No | A Go duration greater than zero, such as `30s` or `10m`, or `none` for a command with no time limit. When it is missing, the default of the registry index applies, which is `10m` unless the index sets another value. The index value must be a duration, not `none`. The consent screen tells the user when a command can run with no time limit, so the user sees it before approving. |
| `gracePeriod` | No | A Go duration greater than zero and at most `60s`, such as `30s`. The default is `5s`. It is the time between the request to stop (`SIGTERM`, Ctrl-C or the timeout) and the kill. It is not part of the approval. |
| `output` | No | An object with the booleans `json`, `csv` and `agentMode`. Only the modes that are `true` are allowed. A missing `output` allows no mode. |
| `permissions` | No | An object with `scopes`, `hosts`, `files` and `env`. See [Permissions](#permissions). |

### Flag

| Field | Required | Rules |
| --- | --- | --- |
| `name` | Yes | The same form as a command name. It cannot be a flag that the CLI owns: `tenant`, `json`, `json-compact`, `csv`, `agent-mode`, `no-input`, `no-color`, `debug` or `help`. Names are unique within the command. |
| `shorthand` | No | One ASCII letter, used as `-x`. It cannot be `h`, and it is unique within the command. |
| `type` | Yes | One of `string`, `bool`, `int`, `float` or `stringArray`. |
| `description` | Yes | At least one character. |
| `default` | No | The default value, written as text. A `bool` is `true` or `false`. A number is written in plain decimal form, such as `10`, `-3`, `0.5` or `1e3`, without a plus sign, leading zeros, another base or digit separators. It must fit the `type`, and it must be one of the `enum` values when there is an `enum`. A `float` default may be written differently from the enum value that it equals, such as `1.0` for `1`. A `stringArray` flag cannot have a default, and neither can a required flag. |
| `enum` | No | The values the flag allows, as text. Each value must fit the `type`, and a value cannot repeat. Two numbers that are the same number, such as `1` and `1.0`, count as a repeat. A `bool` flag cannot have an enum. For a `stringArray` flag the values apply to each element. |
| `required` | No | `true` when the command cannot run without the flag. A `bool` flag cannot be required. |

The CLI shows the flags of a plugin and does not check their values. The `default`, `enum` and `required` fields are metadata. The help of the command shows `(required)`, `(one of: ...)` and the default. Shell completion offers the `enum` values after the flag. `auth0 commands --json --detailed` lists the three as the keys `default`, `enum` and `required`. The `default` key shows the default of the flag as it appears in help, so a flag without a default of its own shows the zero value of its type. The CLI does not validate a value, apply a default or refuse a missing required flag before it starts the plugin. The plugin receives the arguments exactly as they were typed, and it applies its own default and rejects a value that is not allowed. `plugin dev validate` checks that the metadata in the manifest is consistent.

### Permissions

Every list is optional, and so is `permissions` itself. A command that leaves them all out asks for nothing, and it installs and runs like any other command.

| Field | Required | Rules |
| --- | --- | --- |
| `scopes` | No | A list of scope objects, with no repeated name. See [Scope](#scope). The proxy uses them. |
| `hosts` | No | A list of objects with `host` and `reason`. `host` is a lowercase host name with no scheme, port or path. A single `*.` at the start is allowed, and it must be followed by at least two labels, such as `*.amazonaws.com`. |
| `files` | No | A list of objects with `path`, `access` and `reason`. `access` is `read` or `write`. |
| `env` | No | A list of objects with `name` and `reason`. `name` is an uppercase environment variable name. A name that starts with `AUTH0_`, in any case, is refused. |
| `secrets` | No | Experimental. A list of objects with `path` and `reason`. Each entry asks to keep one response field that the proxy otherwise removes as secret, for runs of this command only. `path` is a secret path pattern, such as `$.resource_servers[*].token_encryption.encryption_key`. A command has at most 10 entries, and a path appears once for each command, without regard to case. See [Secret paths](#secret-paths). |

A command cannot list the same host twice, the same environment variable name twice, or the same path and `access` pair for a file twice.

Every `reason`, and the `path` of a file, is free text. It must have at least one character, and it cannot hold control characters, format characters, the Unicode line and paragraph separators, or invisible characters: the filler characters U+115F, U+1160, U+17B4, U+17B5, U+2800, U+3164 and U+FFA0, and the variation selectors U+FE00 to U+FE0D and U+E0100 to U+E01EF. The variation selectors U+FE0E and U+FE0F are allowed after a visible character, so an emoji such as a warning sign can be written, but text made only of them is refused. The same holds for the text of the registry index. A reason has at most 200 characters, and the path of a file at most 1024. The `path` of a secret is not free text. It follows the grammar in [Secret paths](#secret-paths) and has at most 300 characters. The consent screen shows the reasons, so write them for the person who approves the plugin.

Hosts and files are declared, not enforced. Scopes and environment variables are enforced: the proxy checks scopes at run time, and only the declared environment variables reach the plugin. A secret path is enforced too. It lets the proxy leave one field in the responses of the command that declares it, and it changes nothing for any other command.

### Scope

A scope is an object. A reason is required, because the person who approves the plugin reads it.

| Field | Required | Rules |
| --- | --- | --- |
| `name` | Yes | A lowercase letter, then lowercase letters or underscores, a colon, then lowercase letters, digits or underscores, such as `read:clients` or `bulk_import:users`. |
| `reason` | Yes | Why the plugin needs the scope, with 1 to 200 characters. It cannot contain the phrase `(used if available)` in any letter case, because the consent screen adds that phrase to an optional scope. |
| `optional` | No | `true` when the plugin still works, with fewer results, without the scope. The default is `false`. |

```json
{"name": "read:clients", "reason": "List the clients to find the one to report on"}
```

An optional scope is requested like any other, and the proxy allows its calls. When the session was not granted it, Auth0 answers such a call with `insufficient_scope`. The CLI does not fail the run for that, and it never starts a login by itself. The `auth0 login` line that adds the scope is printed when you install, update or approve the plugin, not during a run. A refused call shows up in the summary of denied calls and in `details.deniedCalls`. The plugin can read `AUTH0_PLUGIN_GRANTED_SCOPES` to see which of its declared scopes the session has. The consent screen marks an optional scope with `(used if available)`.

A field scope shows more fields of a call that another scope already allows. An example is `read:connections_options` on `GET /api/v2/connections/{id}`. You declare it in the same list as any other scope, and the manifest has no extra key for it. The scope table of the registry lists, for each route, the scopes that allow it in `anyOf` and the field scopes in `fieldScopes`. A field scope allows only the routes that list it, and it opens no other route. A dev policy uses the same form. `plugin dev validate` warns about a declared scope that allows no route.

A scope that appears in several commands can have a different reason or `optional` value in each. The plugin is then asked for the scope as required when any of its entries is not optional.

### Secret paths

Experimental. The proxy removes the secret fields that the registry lists from every response, see [Secret fields are removed](contract.md#secret-fields-are-removed). A command can ask to keep one of them, for a check that needs the real value. Each entry of `permissions.secrets` is an object with these fields:

| Field | Required | Rules |
| --- | --- | --- |
| `path` | Yes | A secret path pattern with at most 300 characters. It starts with `$.` or `$[*]` and ends in a name. A name has only ASCII letters, digits, underscores and hyphens. A step is `.name`, `[*]` or `..name`, as [Secret fields by path](building.md#secret-fields-by-path) explains. A bare name, and a path that starts with `..`, are refused. |
| `reason` | Yes | Why the plugin needs the value, with 1 to 200 characters. |

```json
{
  "path": "$.resource_servers[*].token_encryption.encryption_key",
  "reason": "The token encryption check needs to see that a public encryption key is configured for an API. It reads only whether the key is present, never its content."
}
```

A command has at most 10 secret paths, and a path appears once for each command, without regard to case. Two commands can ask for the same path.

- **What it does.** For a run of the command that declares the path, the proxy leaves the member at that path in the response, with its value. Every other command of the plugin, and every other plugin, still gets the field removed.
- **What it does not do.** Keeping a member does not keep what is below it. Keeping `$.options` leaves `$.options.client_secret` removed. A member of the same name at another place is also still removed.
- **When it has an effect.** A path only matters when the registry would remove that field. A path that the secret fields do not cover changes nothing. `plugin dev validate` warns about it.
- **Approval.** The paths and their reasons are part of the permissions that a person approves. The consent screen lists them first, under `Secret fields`, and `d` shows them again under `Secret paths`. Adding, removing or changing a path asks for a new approval.
- **Catalog.** `plugin dev validate` warns that the plugin catalog reviews or refuses plugins that ask to keep secret fields.
- **Failure.** A path that cannot be used stops the run before the plugin starts, with the reason `plugin_secret_invalid`.

`auth0 plugin info` counts the secret paths in the `PERMISSIONS` row, and it lists them with their reasons in a `SECRET FIELDS` row. See [Building a plugin](building.md#secret-fields-experimental) for when to use them.

### What the approval covers

The approval of a plugin is keyed on a hash of the permissions of all commands, and of each command's name and `interactive` value. For a scope, the hash includes the name, the reason and the `optional` value. For a secret path, it includes the path and the reason. The name of a command is its full name, with all its words. `auth0 plugin info` shows this hash as `PERMISSIONS HASH`. Changing any of these values asks for a new approval. A command with `timeout` set to `none` is part of the hash, so setting or removing `none` asks for a new approval too. Changing `description`, `flags`, `exitCodes`, `output` or `version` does not, and neither does a change between two durations. `output.agentMode` is not part of the hash either, because it only decides whether the plugin may run in agent mode. Changing it in an update does not ask for a new approval.

## Platforms

The platform names in `platforms` are these seven. The CLI picks the platform for the machine that runs it.

| Name | Operating system | Architecture | C library |
| --- | --- | --- | --- |
| `darwin-arm64` | macOS | arm64 | Not applicable |
| `darwin-x64` | macOS | x64 | Not applicable |
| `linux-x64` | Linux | x64 | glibc |
| `linux-arm64` | Linux | arm64 | glibc |
| `linux-x64-musl` | Linux | x64 | musl |
| `linux-arm64-musl` | Linux | arm64 | musl |
| `windows-x64` | Windows | x64 | Not applicable |

On Linux, the CLI checks which C library the system uses, and it picks the `musl` names on a musl system such as Alpine. The CLI installs `.tar.gz` and `.zip` archives. The starter projects pack Windows archives as `.zip` and the others as `.tar.gz`.

## Paths

The CLI keeps its settings and plugins in the directory `~/.config/auth0` on macOS and Linux. It finds the home directory from the `HOME` environment variable on every system. When `HOME` is not set, it uses the home directory of the system, which on Windows is your user profile folder. The paths below are relative to that directory.

| Path | What it holds |
| --- | --- |
| `config.json` | The tenants and the default tenant. |
| `plugins/` | The plugin store. The directory is created with owner-only permissions. `plugin dev link` does not change the permissions of a directory that already exists. It refuses one that a group or other users can write to, or that another user owns (Unix). A directory owned by root is accepted too. |
| `plugins/plugins.lock.json` | The installed plugins: the active version, the previous version, the pinned version and the hashes of the binary, the manifest and the archive. |
| `plugins/approvals.json` | The approvals of each plugin, per tenant. The file is readable and writable by the owner only. The CLI refuses it when a group or other users can write to it, or when another user owns it (Unix). A file owned by root is accepted too. |
| `plugins/dev-links.json` | The local builds that `plugin dev link` linked: the directory, the executable and, when `--policy` was given, the dev policy file. The CLI refuses the file the same way as `approvals.json`, and every ID in it must be a valid plugin ID, `registry/name`. Its keys are case-sensitive. |
| `dev-policy.json` | Not in this directory. It sits next to `plugin.json` in the directory of a linked build, and holds the scope rules of that build. Only a linked build in dev mode reads it. See [Building a plugin](building.md#the-dev-policy). |
| `plugins/registries/auth0/` | The cache of the registry: `metadata/` with the latest `timestamp.json`, `snapshot.json` and `targets.json`, `roots/` with the roots after the first one (`<N>.root.json`, from 2 up), `refs/` with the version lists of plugins (`<sha256>.json`), so the versions of a plugin can be listed offline once they are cached, `index.json`, `state.json` with the newest index version accepted and the time of the last refresh, and the lock file `.lock` that guards them. The first root is built into the CLI and is not stored. |
| `plugins/store/<registry>/<name>/<version>/` | The files of an installed version: the executable and `plugin.json`. For example, `plugins/store/auth0/checkmate/1.0.0/`. |
| `plugins/tmp/` | The staging area for downloads and installs. |
| `plugins/hint.json` | The time that the update hint was last shown, for each plugin. |
| `plugins/.lock`, `.approvals.lock`, `.dev-links.lock` | Lock files that stop two CLI processes from changing the same file at the same time. |

On Windows, the CLI builds the same paths from the `HOME` environment variable. If `HOME` is not set, which is the usual case on Windows, it uses your user profile folder, so `config.json` and the `plugins` folder are both in `.config\auth0` there. Only when the CLI finds no home directory at all are the paths relative to the current directory.

## Environment variables your plugin receives

The CLI builds the environment of a plugin from three parts. Nothing else from your environment reaches the plugin.

**Set by the CLI for every run:**

| Variable | Value |
| --- | --- |
| `AUTH0_PLUGIN_DOMAIN` | The address of the proxy, as `host:port`. It is not the tenant domain. |
| `AUTH0_PLUGIN_MANAGEMENT_TOKEN` | A secret for this run only. The proxy accepts it instead of a token. |
| `AUTH0_PLUGIN_CA_CERT` | The path of a PEM file with the certificate of the proxy alone. The certificate is valid for a year. |
| `SSL_CERT_FILE` | If the variable is set to a certificate file of yours, a file with your certificates followed by the certificate of the proxy, in a folder that the CLI removes when the run ends. Otherwise, the same file as `AUTH0_PLUGIN_CA_CERT`. |
| `NODE_EXTRA_CA_CERTS` | The same as `SSL_CERT_FILE`, for runtimes that read this variable. |
| `NO_PROXY`, `no_proxy` | The value from your environment, with the loopback addresses added, so that calls to the proxy do not go through a proxy of your own. |
| `AUTH0_PLUGIN_TENANT` | The tenant that the run is for. |
| `AUTH0_PLUGIN_GRANTED_SCOPES` | The scopes of the running command that the session has, separated by spaces. It is advice only. It is unset when the CLI does not know the scopes of the session, and empty when the session has none of them. It names only scopes that the command declared, and it never carries a token. |
| `AUTH0_PLUGIN_JSON`, `AUTH0_PLUGIN_JSON_COMPACT`, `AUTH0_PLUGIN_CSV` | `true` or `false`, from the output flags. In agent mode, `AUTH0_PLUGIN_JSON` is `true`. |
| `AUTH0_PLUGIN_AGENT_MODE`, `AUTH0_PLUGIN_NO_INPUT`, `AUTH0_PLUGIN_NO_COLOR`, `AUTH0_PLUGIN_DEBUG` | `true` or `false`, from the global flags. |

**Copied from your environment, when set and not empty:**

| Variable | Note |
| --- | --- |
| `PATH`, `HOME`, `LANG`, `LC_ALL`, `LC_CTYPE`, `TERM`, `TMPDIR` | The basic settings of a process. |
| `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY`, `http_proxy`, `https_proxy`, `no_proxy` | Proxy settings of your network. |
| `SystemRoot`, `SystemDrive`, `windir`, `TEMP`, `TMP`, `USERPROFILE`, `USERNAME`, `HOMEDRIVE`, `HOMEPATH`, `APPDATA`, `LOCALAPPDATA`, `ProgramData`, `ALLUSERSPROFILE`, `ProgramFiles`, `ProgramFiles(x86)`, `PROCESSOR_ARCHITECTURE`, `PATHEXT`, `ComSpec` | Windows only. None of them holds a secret. |

**Declared by the command:** every name in `permissions.env` is copied from your environment when it is set and not empty. A name that starts with `AUTH0_` is never copied, even when the manifest asks for it.

When a name is set both by the CLI and by your environment, the CLI's value wins.

## Environment variables the CLI reads

| Variable | Effect |
| --- | --- |
| `AUTH0_CLI_PLUGIN_DEV_MODE` | Turns on the `auth0 plugin dev` commands and makes the CLI read the links of `plugin dev link`. Only the exact value `true` turns it on. |
| `AUTH0_CLI_PLUGINS_DISABLED` | A value of `true`, or any value that is not a boolean, turns the plugin commands off for install, update, approve, running a plugin, and the author commands `plugin dev link` and `plugin dev unlink`. Search, list, info, uninstall and the other author commands still work. |
| `AUTH0_CLI_PLUGIN_APPROVALS` | Pins the approved permissions of plugins for CI. The value is a comma-separated list of `registry/name@sha256:<64 lowercase hex digits>`, where the hash is the permissions hash that `auth0 plugin info` shows. A pin is used in agent mode too. The CLI never writes a pin to disk. A malformed entry is an error. |
| `AUTH0_CLI_PLUGIN_UPDATE_HINT` | `false`, or any value that is not a boolean, turns off the one-line hint about a newer version. The hint is shown at most once a day for each plugin, on stderr, after a plugin ran. |
| `AUTH0_AGENT_MODE` | `true` or `false`. It overrides the detection of agent mode. The `--agent-mode` flag wins over it. |
| `AUTH0_CLI_ANALYTICS` | `false` turns off usage tracking, including the events of the plugin commands. |
| `AUTH0_CLI_AUTH_MODE`, `AUTH0_DOMAIN`, `AUTH0_CLIENT_ID`, `AUTH0_CLIENT_SECRET`, `AUTH0_API_TOKEN` | Environment login. With `AUTH0_CLI_AUTH_MODE=env`, the plugin commands use `AUTH0_DOMAIN` as the tenant when you pass no `--tenant`. |

## Author commands

These commands need `AUTH0_CLI_PLUGIN_DEV_MODE=true`. [Building a plugin](building.md) walks through them.

| Command | Flags | What it does |
| --- | --- | --- |
| `auth0 plugin dev create <name>` | `--lang`, `--author`, `--bugs`, `--id`, `--version`, `--description`, `--command`, `--command-description`, `--dir`, `--license`, `--scopes`, `--from`, `--json`, `--json-compact` | Writes a new project. `--scopes` puts every scope on both starter commands, the first command and `report show`, and each scope gets a generic reason in `plugin.json` that you should change. Empty and repeated scopes are dropped. The starter `dev-policy.json`, which is written with owner-only permissions (0600), is derived from `--scopes`: `read:X` adds `GET /api/v2/X` and `GET /api/v2/X/{id}`, `create:X` adds `POST /api/v2/X`, `update:X` adds `PATCH /api/v2/X/{id}`, and `delete:X` adds `DELETE /api/v2/X/{id}`. An underscore in `X` becomes a hyphen. A scope that no rule covers, such as `blacklist:tokens`, gets a warning. The `--json` result has the warnings in a `warnings` list. |
| `auth0 plugin dev validate [path]` | `--bin`, `--json`, `--json-compact` | Checks `plugin.json`. If a `dev-policy.json` sits next to it, the command also checks that the file is valid, that every scope a command declares has a rule, and that every rule allows at least one declared scope. A missing file is not a problem. The command also prints warnings, which do not make the check fail. When there is no usable dev policy, it warns about a declared scope that allows no route in the scope table of the registry index that the CLI saved earlier. The warnings go to stderr, and the `--json` result has them in a `warnings` list. |
| `auth0 plugin dev link [path]` | `--bin`, `--policy`, `--json`, `--json-compact` | Links a local build. `--policy <file>` names the dev policy to use instead of `dev-policy.json` in the plugin directory. A relative path is made absolute, and the link stores it. The command checks the policy when it links. The ID must start with `auth0/`. An ID for another registry is refused with the message `the ID <id> must start with auth0/, because the only registry this CLI knows is "auth0"`. A directory with no `dev-policy.json` is linked with a warning, and the plugin does not run until the file exists. A `dev-policy.json` that is older than `plugin.json` also gets a warning, because it may not cover what the plugin declares now. When an installed plugin has the same name, the link takes its place. The command warns about it, and the `--json` result has `replacesInstalled` set to `true`. |
| `auth0 plugin dev unlink <name>` | | Removes the link and prints `Unlinked <id>.`. With `--json` the result has `id` and `unlinked`. |
| `auth0 plugin dev record <dir>` | | Prints the catalog version record of the plugin in the directory, as one JSON document: `id`, `version`, `engines`, `platforms`, `permissionsHash`, `permissions` and `commands`. It is built from `plugin.json` with the same code that the approval and the install use, so the record cannot disagree with the plugin. The artifacts are not in it, because they come from the build and the archive. The manifest must pass the checks of `plugin dev validate`. The command works offline and writes nothing. It has no `--json` flag, because the output is always JSON. |
| `auth0 plugin dev policy generate [path]` | `--force`, `--json`, `--json-compact` | Writes `dev-policy.json` next to `plugin.json`, with a rule for every call that the declared scopes allow. A field scope counts, and it allows only the calls that list it. The rules come from the scope table of the registry index that the CLI saved earlier, so the command works offline but needs that copy. `auth0 plugin search` downloads it. In a build that embeds no trusted registry root, the index cannot be verified, so there is no copy and the command fails with `plugin_scope_table_unavailable`. The command does not replace an existing file unless you give `--force`. It fails when no declared scope allows any call, and it warns about a declared scope that allows no call. The file is readable by its owner only. The `--json` result has `path`, `rules` and `warnings`. |

The format of `dev-policy.json` is a `rules` list of `method`, `path` and `anyOf`, with an optional `fieldScopes` list on a rule, and an optional `secretFields`. `secretFields` is either a list of names, which are removed at any depth, or an object with `anywhere` and `paths`, which follow the same rules as the secret fields of the registry. [The dev policy](building.md#the-dev-policy) describes it, and [Plugin contract](contract.md#secret-fields-are-removed) describes the rules for secret fields.

When a plugin runs in dev mode, the CLI warns if `dev-links.json` is damaged. It then ignores every link, so the installed plugin runs. It also warns when the name of a linked plugin has become the name of a core command, because the core command runs instead of the build. `auth0 commands --json` marks the commands of a linked plugin with `linked: true`.

## Exit codes and errors

The exit code of a plugin is the exit code of the command. A plugin that finishes with a non-zero code is a result of the plugin, not a failure of the CLI.

| How the run ended | Exit code of `auth0` |
| --- | --- |
| The plugin exited with 0. | 0 |
| The plugin exited with a code from 1 to 255. | The same code. |
| A signal ended the plugin, on macOS and Linux. | 128 plus the number of the signal, such as 143 for `SIGTERM`. |
| The plugin exited with a code that is not in the range 1 to 255, or the CLI could not tell the code. | A code from 1 to 255, worked out as `((code - 1) mod 255) + 1`, so 300 becomes 45. A code of 0 that came with an error, or of -1, becomes 1. A failure never turns into 0. |
| The plugin ran past its timeout, could not be started, or was stopped by `SIGTERM` or `SIGHUP` sent to the CLI. | 1 |
| You pressed Ctrl-C. | 130 |
| The CLI refused or failed before the plugin started, such as a missing approval or a login that is needed. | 1 |

In human output, the CLI prints no line of its own when a plugin exits with a non-zero code, because the plugin printed its own message. Failures that belong to the CLI are printed as before. A plugin exit is not sent to crash reporting. The usage event of the plugin run records that the run failed and the reason `plugin_exit`. It does not carry the exit code. See [Telemetry](security.md#telemetry).

With `--json`, `--json-compact` or agent mode, a failure prints one object on stderr, and the process still exits with the code in the table. The example below is the failure of an installed plugin in the current build, which does not embed a trusted registry root yet:

```json
{"error":{"code":"validation","reason":"plugin_registry_no_root","message":"this build of the auth0 CLI cannot use the plugin registry yet. Update the auth0 CLI to a release that supports plugins: no trusted registry keys are embedded in this build"}}
```

The `code` is a class of failure: `usage`, `validation`, `auth`, `not_found`, `plugin` or `unknown`. The `reason` says which failure it was. A failure of the plugin run itself, which has the reason `plugin_exit`, `plugin_timeout`, `plugin_interrupted` or `plugin_start_failed`, also carries `details`:

| Key | Meaning |
| --- | --- |
| `pluginId` | The ID of the plugin. |
| `version` | The version that ran. |
| `exitCode` | For the reason `plugin_exit`, the raw exit code of the plugin, so a plugin that exited with 300 shows 300 while the process exits with 45. For any other failure of a run, the exit code of the CLI. It is left out when the code is 0. |
| `deniedCalls` | The calls that the proxy denied or that Auth0 refused. It is always a list, and an empty list when nothing was denied. A failure that happens before the proxy starts, such as a missing approval, is not a failure of the run and has no `details` of this kind. |

Here is the failure of a plugin that exited with 3 after Auth0 refused one call:

```json
{"error":{"code":"plugin","reason":"plugin_exit","message":"checkmate 1.0.0 exited with code 3","details":{"pluginId":"auth0/checkmate","version":"1.0.0","exitCode":3,"deniedCalls":[{"kind":"refused","method":"GET","path":"/api/v2/hooks","status":403,"errorCode":"hooks_not_allowed","message":"Hooks are not allowed for this tenant, please use Actions instead.","count":1}]}}}
```

Each entry of `deniedCalls` has these keys. The list holds at most 20 entries of each `kind`.

| Key | Meaning |
| --- | --- |
| `kind` | `scope` for a call that failed because of a missing scope, `refused` for a call that Auth0 refused for another reason, or `rejected` for a call that the proxy rejected for another reason, such as a wrong `Host` header, a path that is not canonical, a method that is not allowed, an ambiguous path or a forbidden path. |
| `method`, `path` | The call. |
| `scope` | The scope that would have allowed the call. It is there for `scope` only, and only when the CLI knows it. |
| `status` | The HTTP status that Auth0 answered with. It is left out when the proxy itself denied the call. |
| `errorCode`, `message` | The code and the message of Auth0, cleaned and cut to a bounded length. They are left out when the proxy denied the call. A `rejected` entry has the code that the proxy gave in `errorCode`. |
| `count` | How many times the same call was denied. |

The human summary that the CLI prints after a run is not changed. [Plugin contract](contract.md#exit-codes) explains what a plugin author can rely on.

## Reason codes

| Reason | Class | Meaning |
| --- | --- | --- |
| `plugin_dev_mode_required` | validation | A `plugin dev` command ran without `AUTH0_CLI_PLUGIN_DEV_MODE=true`. |
| `plugin_create_invalid` | validation | `plugin dev create` refused the input: a missing value, a name or URL that is not valid, an ID that is not `auth0/<name>`, a directory that is not empty, a parent directory that does not exist, or a `--from` tree that is not allowed. |
| `plugin_manifest_invalid` | validation | `plugin dev validate` found problems in the manifest or in `dev-policy.json`, or the `--bin` file cannot run. |
| `plugin_link_invalid` | validation | `plugin dev link` refused the directory: the manifest is not valid, the executable is missing, the ID is not `auth0/<name>`, or the dev policy cannot be used (a file given with `--policy` that is missing or exists but is not valid, or a `dev-policy.json` that is not valid). |
| `plugin_dev_policy_missing` | validation | A linked plugin was run, and there is no dev policy at the path that the link uses. The plugin did not start. |
| `plugin_dev_policy_invalid` | validation | A linked plugin was run, and its dev policy cannot be used: it cannot be read, is too large, is not the JSON the CLI reads, or has rules or secret field names that are not valid. The plugin did not start. |
| `plugin_not_linked` | validation | `plugin dev unlink` was given a plugin that is not linked. |
| `plugin_scope_table_unavailable` | validation | `plugin dev policy generate` has no saved copy of the registry index that it can use, or the copy has no scope table. Run `auth0 plugin search` to download it. |
| `plugin_policy_exists` | validation | `plugin dev policy generate` found a `dev-policy.json` already. Use `--force` to replace it. |
| `plugin_policy_empty` | validation | None of the declared scopes allows a call in the scope table, so there is nothing to write. |
| `plugin_policy_invalid` | validation | The rules that `plugin dev policy generate` made did not pass the checks of a dev policy. |
| `plugin_name_reserved` | validation | The name of the plugin is the name of a core command. |
| `plugin_reference` | validation | The plugin reference is not valid, or it has a version where only a name is allowed. |
| `plugin_update_target` | validation | `plugin update` got neither a plugin name nor `--all`, or it got both. |
| `plugin_not_installed` | validation, or `not_found` | The plugin named in the command is not installed. When a command name matches a plugin of the saved registry index that is not installed, the class is `not_found`, and the details name the install command. |
| `plugin_no_tenant` | validation | The command has no tenant. Pass `--tenant`, or log in. |
| `plugin_tenant_mismatch` | auth | The session belongs to another tenant than the one the plugin is approved for. |
| `plugin_command_missing` | validation | The command is not in the manifest of the installed or linked plugin. The manifest changed since the run started. |
| `plugin_changed` | validation | The plugin changed while the session was being opened. For a linked build this includes `dev-policy.json`, which must be the file that was approved. Run it again. |
| `plugin_verification_failed` | validation | The installed files do not match what was installed. Reinstall the plugin. |
| `plugin_registry_unavailable` | validation | The registry index cannot be verified or cannot be used, so the installed plugin did not start. A linked build does not use the registry index. |
| `plugin_registry_no_root` | validation | This build of the CLI embeds no root of trust for the registry, so it cannot verify any index. Reconnecting does not help. Update the CLI to a release that supports plugins. |
| `plugin_engines_unmet` | validation | The CLI is not in the `engines.auth0-cli` range of the installed version. It is checked on every run, before anyone logs in, and a linked build is not checked. Use a CLI in that range, or update the plugin. |
| `plugin_revoked` | validation | The installed version was revoked in the registry. Update the plugin. |
| `plugin_interactive` | usage | An interactive command ran with `--no-input`, in agent mode, or without a terminal. |
| `plugin_output_unsupported` | usage | The command was asked for an output mode that its manifest does not declare. |
| `interactive_approval_required` | validation | `plugin approve` ran where nobody can answer: in agent mode, with `--no-input`, or without a terminal. Only a person approves a plugin. The message has the command to run in a terminal. |
| `plugin_not_approved` | validation | The plugin is not approved for the tenant, or its permissions changed since the last approval. For a linked build, a change to `dev-policy.json` counts too. |
| `plugin_approvals_damaged` | validation | The approvals file cannot be read. |
| `plugin_approval_check` | validation | The approvals could not be checked. |
| `plugin_timeout_invalid` | validation | The timeout of the command cannot be used. |
| `plugin_secret_invalid` | validation | The secret paths that the command asks to keep under `permissions.secrets` cannot be used, or there are more than the 10 that are allowed. The run did not start. The message names the plugin and the command, and not the path. |
| `plugin_output_conflict` | usage | Two or more of `--json`, `--json-compact` and `--csv` were given to a plugin command. They are mutually exclusive. |
| `plugin_store_path` | validation | The CLI has no usable home directory, so no plugin commands are registered, and each plugin command fails with this reason. |
| `local_validation` | validation | A value that the CLI reads from the environment or the config cannot be used. For example, an entry of `AUTH0_CLI_PLUGIN_APPROVALS` is malformed. The message names the value. |
| `plugin_ambiguous_subcommand` | usage | A command that runs and has commands below it, such as the root command, was called with the name of one of those commands among its arguments, before a bare `--`. The CLI cannot tell it from the value of a flag. Put the command name first, write the value as `--flag=value`, or put the argument after `--`. See [Nested commands](building.md#nested-commands). |
| `plugin_session_unavailable` | auth | The run has no login session. Run `auth0 login`. |
| `plugin_exit` | plugin | The plugin exited with a non-zero code. The CLI exits with the same code, as [Exit codes and errors](#exit-codes-and-errors) says, and the raw code is in `details.exitCode`. |
| `plugin_timeout` | plugin | The plugin ran past its timeout, and the CLI stopped it. |
| `plugin_interrupted` | plugin | The run was stopped by Ctrl-C, `SIGTERM` or `SIGHUP`. After Ctrl-C in JSON or agent mode, the CLI prints this error with `exitCode` 130 and the `deniedCalls`. |
| `plugin_start_failed` | plugin | The CLI could not start the plugin process. |

Some errors have no reason of their own. They carry the reason `unclassified` with the code `unknown`, and the message names the cause. The table for running a plugin in [Troubleshooting](troubleshooting.md#running-a-plugin) lists the refusal caused by `AUTH0_CLI_PLUGINS_DISABLED`. The other messages without a reason are listed in [Install and update](troubleshooting.md#install-and-update) and in [Other messages](troubleshooting.md#other-messages).

## Proxy error codes

The proxy answers a call that it does not forward with the HTTP status below. The body has `statusCode`, `error`, `message` and `errorCode`. Read `errorCode` to find the reason.

| `errorCode` | HTTP status | When |
| --- | --- | --- |
| `invalid_proxy_token` | 401 | The per-run secret is missing or wrong. |
| `bad_request` | 400 | The request is malformed, its path is not canonical or ambiguous, or its query string has characters that are not allowed. |
| `method_not_allowed` | 405 | The HTTP method is not allowed for this path. |
| `uri_too_long` | 414 | The request target is too long. |
| `forbidden_path` | 403 | The path is not allowed through the proxy. |
| `no_scope_rule` | 403 | The endpoint is not in the scope table of the registry index. For a linked build, no rule of its dev policy matches the call. |
| `insufficient_scope` | 403 | The command did not declare a scope that allows the call. The message names the scope to add. Auth0 can answer a call with the same code when the session was not granted a scope that the command declared. |
| `payload_too_large` | 413 | The request body is too large. |
| `session_expired` | 401 | The session needs a login, or the proxy cannot renew it. For a user login, run `auth0 login`. It also comes when the run has reached its refresh limit, and, in a run with no time limit, after five failed renewals in a row. It comes at once, in any run, when Auth0 answers 401 again for a token that the proxy has just renewed, and when you log out of the tenant during the run. |
| `unsupported_response` | 502, or the status of an error answer | The response from Auth0 is not JSON, or it is too large for the proxy to check. For an error status from 400 to 599, the plugin gets that status, see [Answers of Auth0](#answers-of-auth0). |
| `upstream_redirect` | 502 | Auth0 answered with a redirect, which the proxy does not follow. |
| `upstream_failed` | 502, or 503 with `Retry-After` | The proxy could not reach Auth0, could not read its response, or could not renew a token that Auth0 rejected. In a run with a time limit, a failed renewal is a 502. In a run with no time limit, a 503 means that the token could not be renewed right now, or that the renewal failed and may pass, so the plugin should wait and retry. |

The proxy renews a token of a client-credentials session when Auth0 answers 401. It does this up to three times in one run, or at most once a minute for a command with `timeout` set to `none`.

The proxy adds a product token to the `User-Agent` of each call, after the value that the plugin sent, so that tenant logs show which plugin made the call. The token is `auth0-cli-plugin/` and the ID of the plugin, with the slash replaced by a dot. For `auth0/checkmate` it is `auth0-cli-plugin/auth0.checkmate`.

### Answers of Auth0

The proxy gives the plugin the answer of Auth0 as it is, with its status, headers and body, except for the secret fields that it removes and for a 401, which it does not pass on. It sorts the 4xx answers into two kinds for the summary that the CLI prints after the run and for `details.deniedCalls`.

| Answer of Auth0 | What the plugin gets | What the CLI says |
| --- | --- | --- |
| 403 with the `errorCode` `insufficient_scope` | The answer of Auth0. | A scope problem. The summary names the scope to review in `permissions.scopes`, and the entry has the `kind` `scope`. |
| Any other 403 answer, such as a 403 with `hooks_not_allowed` or a 403 with a code the CLI does not know | The answer of Auth0. | A call that Auth0 refused and that is not a scope problem. The summary names the call, the status, and the code and message of Auth0, and gives no advice about scopes, because declaring a scope would not change it. The entry has the `kind` `refused`. |
| 401 | Not the answer of Auth0. The proxy renews the token and sends the call again once, and the plugin gets the answer to that call. When the renewal does not work, it gets `session_expired` or `upstream_failed`, see [Proxy error codes](#proxy-error-codes). | A 401 is never listed as a refused call. |
| 429 | The answer of Auth0, with `Retry-After` and the `X-RateLimit-*` headers unchanged. | The proxy never retries a call that was limited, so the plugin decides whether to wait and try again. It is a normal answer that the plugin handles, so it is not listed in the summary. |

An answer of Auth0 that is not JSON cannot be checked for secret fields, so the proxy does not pass its body on. When the answer is an error with a status from 400 to 599, the plugin gets that status, with the `Retry-After` and `X-RateLimit-*` headers and a JSON body whose `code` is `unsupported_response`. Any other answer that is not JSON becomes a 502 with that code.

The CLI keeps no list of the error codes of Auth0. A plugin that needs to tell a feature that the tenant does not have from a real failure reads the `errorCode` and the `message` of the answer itself.

## Next

- [Building a plugin](building.md) walks through a project from the first command to the approval.
- [Releasing a plugin](releasing.md) explains how a version becomes a release.
- [Security and trust model](security.md) explains how the CLI checks what it installs and runs.
