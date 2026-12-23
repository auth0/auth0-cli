---
layout: default
title: Building a plugin
parent: Plugins
nav_order: 3
---

In this page you create a plugin project, link a build of it to the Auth0 CLI, and run it as `auth0 <name>` while you work on it. The project comes from one of the starter projects that ship inside the CLI, in Go or in TypeScript.

## Before you start

A plugin is an executable plus a `plugin.json` file. The CLI runs the plugin only when you start it through the CLI, as `auth0 <name>`. If you run the executable by hand, it stops and tells you to use the CLI, because the variables that connect it to the CLI are not set:

```text
error: AUTH0_PLUGIN_DOMAIN is not set. This plugin has to be started by the Auth0 CLI: run `auth0 checkmate` instead of running the file directly
```

Plugins are Experimental and ship in a beta release of the CLI. The plugin commands are in beta builds and in builds that you make from source, and a stable release does not have them. A stable tag that you install with `go install` does not have them either. The steps on this page need one of those builds.

The commands for plugin authors, the `auth0 plugin dev` group, are available only in dev mode. Turn dev mode on in the shell you build in:

```sh
export AUTH0_CLI_PLUGIN_DEV_MODE=true
```

Only the exact value `true` turns dev mode on. Dev mode also makes the CLI read the links that `auth0 plugin dev link` creates. Without dev mode a linked build is ignored: `auth0 plugin list` shows nothing, and `auth0 checkmate` is an unknown command. Turn dev mode off on machines where you only use installed plugins, so a local build cannot run there.

Without dev mode, every `plugin dev` command stops with this message:

```text
===  error

 ▸    The commands for plugin authors are available only in dev mode. Turn it on with: export AUTH0_CLI_PLUGIN_DEV_MODE=true.
```

You also need the toolchain of the language you pick: Go 1.26 or later, or Bun, a JavaScript runtime that can also compile a program into one executable. The CI of the starter projects uses Bun 1.4.4, and the commands in this page ran with Bun 1.4.4 and Go 1.26.

## Create a project

`auth0 plugin dev create` writes a new project into a directory. The directory is created when it does not exist, but its parent directory must exist. An empty directory is used as it is. A directory that holds files is refused, because an existing project is never overwritten.

```sh
auth0 plugin dev create checkmate --lang go --author "Platform team" --bugs https://github.com/acme/checkmate/issues
```

```text
 ▸    Created auth0/checkmate in /home/you/checkmate (32 files).
 ▸    Next:
  cd checkmate
  go mod tidy && go build -o checkmate .
  export AUTH0_CLI_PLUGIN_DEV_MODE=true
  auth0 plugin dev link
  auth0 plugin approve checkmate
  auth0 checkmate
 ▸    dev-policy.json holds the scope rules of the linked build. Edit it when the plugin calls routes the starter does not cover, and run auth0 plugin approve checkmate again after any change.
 ▸    To publish it, push the project to a new GitHub repository: the first push to main releases version 0.1.0. Release again with: make release BUMP=minor
```

On Windows, the executable is `checkmate.exe`, so build with `go build -o checkmate.exe .`, and set dev mode in PowerShell with `$env:AUTH0_CLI_PLUGIN_DEV_MODE = "true"`, or in cmd with `set AUTH0_CLI_PLUGIN_DEV_MODE=true`. The `export` line in the commands above is the form for macOS and Linux. It turns dev mode on for the rest of the session of the shell, because linking, approving and running the plugin all need it.

The last line is the CLI's own output. A GitHub release alone does not make the plugin installable, because the registry catalog also has to list it, as a separate step. See [Releasing a plugin](releasing.md).

The path in the first line is an example, and it is the absolute path of the directory. The `cd` line shows the directory as you gave it with `--dir`, or the name of the plugin when you gave none. For a TypeScript project, pass `--lang ts`. The next steps then start with `bun install && bun run build`, and the release command is `bun run release minor`.

The name is the short name of the plugin. It starts with a lowercase letter and holds only lowercase letters, digits and hyphens. The plugin runs as `auth0 <name>`, so the name cannot be the name of a core command such as `apps`. The CLI refuses that name:

```text
===  error

 ▸    Auth0 already has a command named "apps". Plugin names cannot shadow core commands.
```

Windows keeps some names for devices. A name such as `con`, `prn`, `aux`, `nul`, `com1` to `com9` or `lpt1` to `lpt9` is refused on every system, so a plugin that installs on one system installs on all of them:

```text
===  error

 ▸    "auth0/nul" is not a plugin ID in the form registry/name: "nul" cannot be a directory name because it is a device name on Windows.
```

`--lang`, `--author` and `--bugs` are required. In a terminal, `create` asks for any value you leave out. Everything else takes a default. Without a terminal, a missing value is an error:

```text
===  error

 ▸    --lang is required: Language of the starter project: go or ts.
```

### Flags of `plugin dev create`

| Flag | Default | Meaning |
| --- | --- | --- |
| `--lang` | none, required | `go` or `ts`. |
| `--author` | none, required | The team or person that owns the plugin. It becomes `owner.team` in `plugin.json`. |
| `--bugs` | none, required | An HTTPS URL where people report problems. It becomes `owner.bugs`. |
| `--id` | `auth0/<name>` | The plugin ID. The CLI knows one registry, `auth0`, so the ID must be `auth0/` followed by the name. Another value is refused. |
| `--version` | `0.1.0` | The first version, as `MAJOR.MINOR.PATCH` with an optional prerelease such as `-beta.1`. |
| `--description` | `A plugin for the Auth0 CLI` | One line, up to 120 characters. |
| `--command` | the name of the plugin | The name of the first command. When it equals the plugin name, it runs as `auth0 <name>`. Otherwise it runs as `auth0 <name> <command>`. |
| `--command-description` | the plugin description | What the first command does. |
| `--dir` | `./<name>` | Where to write the project. The directory must not exist or must be empty, and its parent must exist. |
| `--license` | `UNLICENSED` | Written into the files of the project. No `LICENSE` file is created. |
| `--scopes` | `read:clients` | Comma-separated Management API scopes. Every scope goes on both starter commands, the first command and `report show`. Pass `--scopes ""` for none. Empty and repeated entries are dropped. Each scope gets a generic reason in `plugin.json`, such as `Reads clients through the Management API for the example commands.`, which you should change to say what your plugin really does with it. The starter `dev-policy.json` is derived from the scopes, see [The dev policy](#the-dev-policy). A scope that is not `read`, `create`, `update` or `delete` followed by a lowercase resource, such as `blacklist:tokens`, gets no starter rule. |
| `--from` | the starter projects in the CLI | A directory of your own starter projects, laid out like the built-in ones. See below. |
| `--json`, `--json-compact` | off | Print the directory, the files, the ID, the language and any warnings as JSON. |

With no scopes, `create` still writes the project and warns you that the sample call will be denied. If you pass scopes that do not include `read:clients`, it warns about the sample call to `/api/v2/clients` in the same way, and that warning is also in the `warnings` list of the `--json` result:

```text
 ▸    The starter commands declare no scopes, so the Management API call of the sample is denied. Add the scopes it needs under permissions.scopes in plugin.json.
```

When the CLI that runs `create` has a version, the manifest also gets `engines.auth0-cli`, set to `>=` followed by the `MAJOR.MINOR.PATCH` of that CLI. A development build writes no `engines` block. See [Engines](#engines).

### Your own starter projects

`--from <dir>` replaces the built-in projects with your own. The directory holds a `go` folder, a `ts` folder, or both, and each one is a complete project. A file named `X.tmpl` is written as `X`. The text `__PLUGIN_NAME__`, `__COMMAND__` and `__LICENSE__` is replaced in every file. A tree may not hold symbolic links, more than 64 files, or more than 256 KB, and it may not hold a `plugin.json`, because `create` always writes one. `create` checks all of this before it writes anything.

## The project layout

The Go project has 32 files, and the TypeScript project has 36. These are the parts you will change.

Go:

```text
checkmate/
  main.go                  starts the command
  commands/
    registry.go            finds the command from the arguments
    clients.go             the sample command
    report.go              the nested sample command, report show
  plugin/
    client.go              the Management API client, pointed at the CLI proxy
    output.go              JSON, table and message helpers
    errors.go              error text and exit codes
    paginate.go            walks every page of a list call
    plugin.go              the name, the version and the exit codes
    stripped.go            remembers which fields the proxy removed
  scripts/release/         the program behind make release
  plugin.json              the manifest
  dev-policy.json          the scope rules for the linked build
  Makefile                 build, test, lint, release
  .goreleaser.yaml         builds and packs the release archives
  .github/                 CI and release workflows
```

TypeScript:

```text
checkmate/
  src/
    index.ts               the entry point
    run.ts                 finds the command and turns errors into exit codes
    commands/
      index.ts             the list of commands
      clients.ts           the sample command
      report.ts            the nested sample command, report show
    lib/                   environment, SDK client, output, errors, flags, pagination, removed fields
  scripts/release.ts       the program behind bun run release
  scripts/version.ts       the version rules of the release program
  plugin.json              the manifest
  dev-policy.json          the scope rules for the linked build
  package.json             build, test, typecheck and release scripts
  .github/                 CI and release workflows
```

Both projects include tests. The Go project calls the Management API with [go-auth0](https://github.com/auth0/go-auth0). The TypeScript project uses the [auth0](https://www.npmjs.com/package/auth0) Node package and compiles to one executable with Bun.

### The manifest

`create` writes `plugin.json` from the values you gave, and it validates the file before it writes anything. This is the manifest of the Go project above:

```json
{
  "$schema": "https://raw.githubusercontent.com/auth0/cli-plugins-registry/main/schema/plugin.v1.schema.json",
  "id": "auth0/checkmate",
  "version": "0.1.0",
  "apiVersion": 1,
  "description": "A plugin for the Auth0 CLI",
  "owner": {
    "team": "Platform team",
    "bugs": "https://github.com/acme/checkmate/issues"
  },
  "platforms": [
    "darwin-arm64",
    "darwin-x64",
    "linux-x64",
    "linux-arm64",
    "linux-x64-musl",
    "linux-arm64-musl",
    "windows-x64"
  ],
  "commands": [
    {
      "name": "checkmate",
      "description": "A plugin for the Auth0 CLI",
      "flags": [
        {
          "name": "format",
          "type": "string",
          "description": "How to print the result: table or json.",
          "default": "table",
          "enum": [
            "table",
            "json"
          ]
        }
      ],
      "exitCodes": [
        {
          "code": 1,
          "meaning": "The command failed, for example the API refused a call"
        },
        {
          "code": 2,
          "meaning": "The input was not valid"
        },
        {
          "code": 3,
          "meaning": "The check found a problem"
        }
      ],
      "interactive": false,
      "timeout": "5m",
      "output": {
        "json": true,
        "csv": false,
        "agentMode": true
      },
      "permissions": {
        "scopes": [
          {
            "name": "read:clients",
            "reason": "Reads clients through the Management API to run the example check."
          }
        ],
        "hosts": [],
        "files": [],
        "env": []
      }
    },
    {
      "name": "report show",
      "description": "Show one client of the tenant",
      "flags": [
        {
          "name": "client-id",
          "type": "string",
          "description": "The ID of the client to show.",
          "required": true
        }
      ],
      "exitCodes": [
        {
          "code": 1,
          "meaning": "The command failed, for example the client does not exist"
        },
        {
          "code": 2,
          "meaning": "The input was not valid"
        }
      ],
      "interactive": false,
      "timeout": "5m",
      "output": {
        "json": true,
        "csv": false,
        "agentMode": true
      },
      "permissions": {
        "scopes": [
          {
            "name": "read:clients",
            "reason": "Reads clients through the Management API to show one client in the example report."
          }
        ],
        "hosts": [],
        "files": [],
        "env": []
      }
    }
  ]
}
```

The starter declares two commands. The first one has the name of the plugin, so it runs as `auth0 checkmate`. The second one, `report show`, is a nested command that runs as `auth0 checkmate report show`, see [Nested commands](#nested-commands). The `format` flag has a default and a list of allowed values, and the `client-id` flag is required, see [Flag metadata](#flag-metadata). The `exitCodes` list documents what each exit code means, see [Input, output and exit codes](#input-output-and-exit-codes). Every scope is an object with a `name` and a `reason`, and it can also be `optional`, see [Scopes and permissions](#scopes-and-permissions). The sample uses `read:clients` in both commands, so the consent screen lists it twice, once with each reason. Every field is described in the [reference](reference.md#pluginjson).

### Engines

`engines.auth0-cli` says which versions of the CLI can run the plugin. It is one or more comparators separated by single spaces, such as `>=1.41.0 <2.0.0`. Each comparator is `>=`, `<=`, `>`, `<` or `=` followed by `MAJOR.MINOR.PATCH` and an optional prerelease. A comparator without a prerelease, such as `>=1.41.0`, compares only `MAJOR.MINOR.PATCH`, so a beta build of 1.41.0 meets it. A comparator with a prerelease, such as `>=1.41.0-beta.3`, compares the whole version including the prerelease, so use it when your plugin needs something that only a later beta has. Build metadata such as `+build.5` is not allowed in the range. When the CLI does not meet the range, the install says which range the plugin needs and which version you have. A CLI that has no version number, such as a build from source, cannot be compared, so it meets any range. The range is checked at install and again on every run, before anyone logs in, so a plugin stops when a CLI update or downgrade leaves the range. The run fails with the reason `plugin_engines_unmet`. A linked build is not checked, because it is in no registry.

## Build, link and run

Build the plugin so that the executable sits next to `plugin.json`, named like the plugin.

For Go:

```sh
cd checkmate
go mod tidy
go build -o checkmate .
```

On Windows, build with `go build -o checkmate.exe .` instead, so the executable is `checkmate.exe`.

`go mod tidy` also writes `go.sum`. For TypeScript:

```sh
cd checkmate
bun install
bun run build
```

The TypeScript build writes `./checkmate` for the machine you are on.

Then link the directory to the CLI:

```sh
auth0 plugin dev link
```

```text
 ▸    Linked auth0/checkmate 0.1.0 from /home/you/checkmate. Run it with: auth0 checkmate
 ▸    Every run prints this line on stderr: Running the linked build of auth0/checkmate 0.1.0 from /home/you/checkmate. Its files are not checked against a release.
 ▸    auth0/checkmate is not approved on any tenant. Log in with auth0 login, then approve it in a terminal with: auth0 plugin approve auth0/checkmate --tenant <tenant>
```

`link` takes a directory as its argument and defaults to the current one. The directory must hold a valid `plugin.json`, and the executable is the file named like the plugin in it, with `.exe` added on Windows. If your build lands somewhere else, pass its path with `--bin`:

```sh
auth0 plugin dev link ./checkmate --bin ./checkmate/dist/checkmate
```

`link` runs the same manifest checks as `plugin dev validate`, and it refuses a manifest with a problem with the reason `plugin_link_invalid`. The ID must start with `auth0/`, and an ID for another registry is refused with the message `the ID <id> must start with auth0/, because the only registry this CLI knows is "auth0"`. The other commands that read a manifest, `validate`, `record` and `policy generate`, refuse such an ID with the same message. It also refuses a missing executable, and a dev policy that cannot be used, which includes a `--policy` file that exists but is not valid. The dev policy is explained [below](#the-dev-policy).

The link is stored in `dev-links.json` in the plugins directory, which is listed in the [paths](reference.md#paths). The CLI reads `plugin.json` and the executable again on every run, so after a change you only rebuild. You link once. Linking the same plugin again replaces the link, and `auth0 plugin dev unlink checkmate` removes it and prints `Unlinked auth0/checkmate.`. The build itself is never touched.

A linked plugin takes the place of an installed plugin with the same name. `auth0 plugin list` marks it:

```text
  ID               VERSION  PINNED  PREVIOUS  SIZE  LINKED  
  auth0/checkmate  0.1.0    no                0 B   yes     
```

A linked plugin is held to the same rules as an installed one: the same proxy, a scope check for every call, and the same approval by a person. The scope check reads the dev policy of the build instead of the registry index. The checks that make no sense for an unpublished build are skipped. Those are the hashes of its files, the lockfile, the registry index and the revocation list.

### The dev policy

An installed plugin is checked against the scope table in the signed registry index, which says which Management API calls each scope allows. A linked build is in no registry, so it has no such table. Instead, the CLI reads a file named `dev-policy.json` that sits next to `plugin.json`. The file is read only for a linked build in dev mode. Installed plugins never read it.

`plugin dev create` writes a starter `dev-policy.json` from the `--scopes` you give. For each scope it adds rules like these:

| Scope | Rules it adds |
| --- | --- |
| `read:X` | `GET /api/v2/X` and `GET /api/v2/X/{id}` |
| `create:X` | `POST /api/v2/X` |
| `update:X` | `PATCH /api/v2/X/{id}` |
| `delete:X` | `DELETE /api/v2/X/{id}` |

An underscore in `X` becomes a hyphen in the path. A scope that does not have the form of a verb and a lowercase resource, for example `blacklist:tokens`, gets no rule. `plugin dev create` warns about such scopes. When the project gets a `dev-policy.json`, `plugin dev validate` fails for a scope that has no rule in it. When it gets none, `validate` has nothing to check. Either way, a linked build is denied the calls that need the scope until a rule for it is added to `dev-policy.json`. When none of the scopes is recognized, no `dev-policy.json` is written. Edit the file for routes that the starter does not cover, such as Management API routes that are not in the scope table yet. This example adds a route that starts a bulk import and one that reads the job. The scope names in it are illustrative, so use the scopes that your tenant needs:

```json
{
  "rules": [
    { "method": "GET", "path": "/api/v2/clients", "anyOf": ["read:clients"] },
    { "method": "GET", "path": "/api/v2/clients/{id}", "anyOf": ["read:clients"] },
    { "method": "POST", "path": "/api/v2/jobs/users-imports", "anyOf": ["create:users"] },
    { "method": "GET", "path": "/api/v2/jobs/{id}", "anyOf": ["read:users"] }
  ],
  "secretFields": ["connection_secret"]
}
```

- `rules` uses the same `method`, `path` and `anyOf` as the registry scope table. A rule can also have `fieldScopes`, a list of scopes that allow the call because they show more fields of the answer. A call is allowed when the command declared at least one scope of `anyOf` or of that rule's `fieldScopes`. A field scope of another rule does not count. A rule for a `POST`, `PUT`, `PATCH` or `DELETE` call that has a `read:` scope in `fieldScopes` lets the call through with read access only, and `approve` warns about it. A `{param}` segment in the path matches any one segment. A call that no rule matches is denied. The file needs at least one rule.
- `secretFields` is optional. It adds fields that the proxy removes from every response, on top of the built-in names: `client_secret`, `signing_keys`, `encryption_key` and `private_key`. The built-in names cannot be removed. It is either a list of names, as in the example, or an object with `anywhere` and `paths`, see [Secret fields by path](#secret-fields-by-path).
- The file is read strictly. Field names are case-sensitive, and an unknown key, a repeated key, a `secretFields` that is `null` or lists nothing, or that has an empty `anywhere` or `paths` list, with a message to leave the key out, a `secretFields` object with a key other than `anywhere` and `paths`, more than one JSON document, a file that is not a regular file, or a file over 1 MiB is refused.
- There is no default. A linked plugin with no dev policy does not run, and a file that cannot be used stops the run too. When the link was made with `--policy <file>`, that file is meant instead of `dev-policy.json`.

#### Secret fields by path

A name in the list form of `secretFields` is removed at any depth. Use the object form when a name is harmless in most places and secret in one. `anywhere` holds the names that apply at any depth, and `paths` holds patterns that point at one place in the response:

```json
{
  "secretFields": {
    "anywhere": ["connection_secret"],
    "paths": ["$[*].options.bindPassword"]
  }
}
```

A path is written like this:

- It starts with `$`, which is the root of the response.
- `.name` is a member called `name`.
- `[*]` is any item of an array.
- `..name` is a member called `name` at any depth below the step before it, through objects and arrays. It is for data that contains itself, such as `$.actions[*]..params.basic.password`.
- A path ends in a name and matches that whole path, not what is above or below it. The match ignores case.

A path has at most 12 steps and 300 characters, and at most two `..` steps. It cannot start with `..`, because `anywhere` does that. A list can hold up to 200 names in `anywhere` and 500 paths. The CLI applies the same checks to a dev policy as the registry applies to the signed index, and `plugin dev validate`, `plugin dev link` and every run report a path that is not valid.

When the proxy removes members from a response, it tells your plugin. See [Removed fields](#removed-fields).

To keep the file somewhere else, or to use one file for several builds, pass it when you link:

```sh
auth0 plugin dev link ./checkmate --policy ./checkmate/policy.json
```

The link stores the path as an absolute path. Without `--policy`, the CLI uses `dev-policy.json` in the plugin directory. If there is no such file when you link, `link` still succeeds, and it warns you that the plugin does not run without one:

```text
 ▸    There is no dev-policy.json in /home/you/checkmate, and a linked plugin does not run without one. Create it next to plugin.json with: auth0 plugin dev policy generate /home/you/checkmate. Or write the calls the plugin makes yourself, for example { "rules": [ { "method": "GET", "path": "/api/v2/clients", "anyOf": ["read:clients"] } ] }, or link again with --policy <file>.
```

A file given with `--policy` must exist.

In dev mode the author of the plugin decides what each declared scope allows. The dev policy is not signed, and nothing else checks it. The person who approves the plugin sees the rules at approval time, as described below. Do not approve a linked build that you did not build or review yourself.

### Generate the dev policy

`auth0 plugin dev policy generate [path]` writes `dev-policy.json` from the scope table of the registry, so you do not write the rules by hand. The path is the directory of `plugin.json` or the file itself, and it defaults to the current directory. The rules cover every call that the scopes in your manifest allow, including the calls that a field scope allows, and they name only the scopes that you declare. A scope that you add later allows nothing until you generate the file again.

```sh
auth0 plugin dev policy generate ./checkmate
```

```text
 ▸    Wrote /home/you/checkmate/dev-policy.json with 2 rules. Check it, then link the plugin with: auth0 plugin dev link /home/you/checkmate
```

The command needs a copy of the registry index that your CLI has already downloaded and verified. It makes no network call of its own, so without that copy it stops and writes nothing:

```text
===  error

 ▸    The scope table of the registry is not available offline: no trusted registry keys are embedded in this build. Download the registry index with: auth0 plugin search.
```

Until the registry root is in the CLI, see [Status](index.md#status), write the file by hand or use the starter file from `plugin dev create`. These are the other things to know:

- The file is written with the same content for the same input, and it is readable only by you. `plugin dev create` writes its starter `dev-policy.json` the same way.
- The command does not replace a `dev-policy.json` that exists, unless you pass `--force`. Without it, the command fails with the reason `plugin_policy_exists`. A change to the file needs a new `plugin approve`.
- A declared scope that allows no call in the scope table gets a warning, such as `scope read:foo allows no route in the scope table or the dev policy`. When no declared scope allows a call, nothing is written.
- `--json` and `--json-compact` print the path, the number of rules and the warnings.
- The manifest must pass `plugin dev validate`.

When you link without `--policy` and the `dev-policy.json` is older than `plugin.json`, `link` warns that the file may not cover what the plugin declares now, and it names the command that writes it again:

```text
 ▸    The dev-policy.json in /home/you/checkmate is older than plugin.json, so it may not cover what the plugin declares now. Write it again with: auth0 plugin dev policy generate /home/you/checkmate --force
```

### Approve and run

A plugin runs on a tenant only after a person approves its permissions there. Approval needs a terminal and a tenant:

```sh
auth0 plugin approve checkmate --tenant example.us.auth0.com
```

The screen shows what the plugin asks for, and your answer is saved for that tenant. Each scope has a line of its own, with the reason that the manifest gives for it indented below. The screen wraps at the width of your terminal, and a file path is shown in full, up to the 1024 characters that the manifest allows, instead of being cut short:

```text
 ▸    auth0/checkmate 0.1.0  A plugin for the Auth0 CLI

This plugin asks to use your Auth0 tenant example.us.auth0.com:

Auth0 API scopes
  read:clients
      Reads clients through the Management API to run the example check.
  read:clients
      Reads clients through the Management API to show one client in the example
      report.

Interactive  no

Each command runs with only the permissions it needs. Hosts and files are
declared by the publisher and are not enforced by the CLI.

Approve for example.us.auth0.com? [y/N/d]  (d shows the exact scopes)
```

The sections are `Secret fields`, `Auth0 API scopes`, `More fields`, `Hosts`, `Files` and `Environment`, followed by the `Interactive` line. `Secret fields` appears only for a plugin that asks to keep secret fields, see [Secret fields](#secret-fields-experimental), and it comes first. A scope that you declare with `"optional": true` shows `(used if available)` after its reason. A scope that the registry lists only as a field scope, which shows more fields of calls that other scopes already allow, appears under `More fields`. You do not mark a field scope in the manifest, because the registry decides it. Type `d` to see the scope names without the reasons, one for each line, with `(optional)` after an optional scope. When the plugin asks for secret fields, `d` lists the secret paths too, under `Secret paths`. Sections for hosts, files and environment variables appear only when the manifest declares them.

`approve` refuses to run without a terminal, in agent mode and with `--no-input`. It reports that only a person can approve a plugin, and it prints the command to run in a terminal:

```text
===  example.us.auth0.com error

 ▸    Only a person can approve a plugin. Run this in a terminal: auth0 plugin approve auth0/checkmate --tenant example.us.auth0.com.
```

Approvals are kept per tenant, so the command also needs a tenant. Pass `--tenant`, or use the default tenant. The error has the reason `interactive_approval_required`.

After a successful approval, the command checks the scopes of the plugin against your login and prints a warning with the `auth0 login` command that adds the missing ones, see [Approve a tenant](managing.md#approve-a-tenant).

For a linked plugin, `approve` also prints the rules of the dev policy before it asks, so you can see what each scope allows:

```text
 ▸    This plugin is linked in dev mode. The dev policy at /home/you/checkmate/dev-policy.json is not signed, and it decides which Management API calls each scope allows. Your approval covers its exact content, so any change to it needs a new approval.
 ▸      GET /api/v2/clients  allows: read:clients
 ▸      GET /api/v2/clients/{id}  allows: read:clients
```

A rule that has `fieldScopes` shows them after the scopes that allow the call, as `field scopes: ...`. The names and paths of `secretFields` are listed too, as the fields that the proxy removes from every response besides the built-in ones.

`approve` warns about two kinds of rules. One is a rule whose path has only `{param}` segments after `/api/v2`, such as `/api/v2/{a}/{b}`, because it matches a call on any resource. The other is a `POST`, `PUT`, `PATCH` or `DELETE` rule that any `read:` scope allows, whether it is one of the `anyOf` scopes or a field scope, because the proxy lets a call through when the command declared any one of the scopes of the rule, so it lets a plugin change something while it holds read access. If the dev policy cannot be used, `approve` warns that the plugin will not run until the file is fixed, and it approves the permissions only.

The approval of a linked build covers the exact bytes of `dev-policy.json` as well as the permissions in `plugin.json`. If an edit makes the file unusable, the next run fails with `plugin_dev_policy_invalid` first. After a valid edit, the next run fails with `plugin_not_approved` until you run `auth0 plugin approve` again. This also holds when the plugin itself edits the file. If the file changes while the plugin is starting, the run stops with `plugin_changed`, and you run it again.

A tenant has one approval for each plugin. Approving the linked build replaces the approval of an installed copy of the same plugin on that tenant, so approve the installed copy again if you use it.

A linked build does not need a registry index. The CLI reads the dev policy and does not use the registry index, so a linked plugin can run in a build of the CLI that has no trusted registry root. Installed plugins still need a registry index that the CLI can verify, and the current build does not embed the registry root yet. See [Status](index.md#status).

After you approve the plugin, `auth0 checkmate` runs the sample command. It lists the clients of the tenant and needs the `read:clients` scope, which the manifest declares. Each run of a linked build prints a line about the dev policy on stderr, next to the line about the linked build:

```text
 ▸    Running the linked build of auth0/checkmate 0.1.0 from /home/you/checkmate. Its files are not checked against a release.
 ▸    Using the dev policy at /home/you/checkmate/dev-policy.json. It is not signed and applies to this linked build only.
```

With no dev policy at the path the link uses (`dev-policy.json` next to `plugin.json`, or the `--policy` file), or with one that cannot be used, the plugin does not start. The reason is `plugin_dev_policy_missing` or `plugin_dev_policy_invalid`, and there is no fallback to a looser policy. See [Troubleshooting](troubleshooting.md#a-linked-plugin-and-its-dev-policy).

### When a call is denied

If the plugin makes a call that the dev policy does not allow, the proxy denies it, and the summary at the end of the run says what to change. When no rule matches the call, the summary prints a rule that you can add:

```text
 ▸    Plugin auth0/checkmate: 1 API call was denied:
        GET /api/v2/stats/daily
      Review permissions.scopes in plugin.json.
      Add to /home/you/checkmate/dev-policy.json: { "method": "GET", "path": "/api/v2/stats/daily", "anyOf": ["<scope>"] } (use {id} where the path has an id)
```

Replace `<scope>` with the scope that should allow the call, and declare that scope in `plugin.json`. When a rule matches but the command did not declare the scope, the summary names the scope, and says to declare it under `permissions.scopes` in `plugin.json`. If the path has characters that a rule cannot hold, the summary says to add a rule for the call without printing a ready-made one. A change to `dev-policy.json`, or to the permissions in `plugin.json`, needs a new `auth0 plugin approve`.

### The development loop

1. Change the code and rebuild.
2. Run `auth0 <name>` again. There is nothing to reinstall or relink.
3. If you change `permissions`, whether a command is `interactive`, or the name of a command, the CLI asks for approval again. The approval is keyed on a hash of those fields only, and a timeout of `none` counts as one of them. Descriptions, flags, timeouts other than `none`, output settings and the version do not change the hash.
4. If you change `dev-policy.json`, the CLI asks for approval again, because the approval of a linked build also covers the exact bytes of that file. Any edit counts, including a change of spacing. An edit that makes the file unusable gives `plugin_dev_policy_invalid` first, and a valid edit gives `plugin_not_approved` until you approve again.

You can see the hash that the CLI computes from your manifest with `auth0 plugin info checkmate`. This is the output after the approval above. For a linked build whose dev policy can be read, the hash also covers `dev-policy.json`, so the value in your output differs from one made from the manifest alone. CI pins of a linked build use the hash that `info` shows:

```text
  ID                auth0/checkmate
  VERSION           0.1.0
  DESCRIPTION       A plugin for the Auth0 CLI
  OWNER             Platform team https://github.com/acme/checkmate/issues
  REQUIRES          none
  PLATFORMS         darwin-arm64, darwin-x64, linux-x64, linux-arm64,
                    linux-x64-musl, linux-arm64-musl, windows-x64
  PERMISSIONS       2 scopes, 0 hosts, 0 file paths, 0 environment variables
  PERMISSIONS HASH  sha256:1e3a138289aa... (whole hash with --json)
  VERSIONS
  INSTALLED         no
  APPROVED TENANTS  example.us.auth0.com
  LINKED            yes, a local build runs in place of any installed copy
  COMMANDS          checkmate
                      1  The command failed, for example the API refused a
                         call
                      2  The input was not valid
                      3  The check found a problem
                    report show
                      1  The command failed, for example the client does not
                         exist
                      2  The input was not valid
```

This is the output in a terminal that is 80 columns wide. The values wrap at the width of the terminal, and a hash that does not fit on a line is shortened to 12 characters of the digest, followed by `... (whole hash with --json)`. Copy the whole hash from `auth0 plugin info checkmate --json`, from the `permissionsHash` key. In a pipe or a script, nothing is wrapped or shortened, and the hash is whole.

After you add another scope to a command, the same command shows one more scope and a different hash. That is why a changed scope needs a new `plugin approve`. Changing only the description or the timeout leaves the hash as it was, except when the timeout is set to or from `none`.

### Notes for Windows

- The executable is the file named like the plugin with `.exe` added, so the plugin `checkmate` is `checkmate.exe`. `plugin dev link` looks for that name unless you pass `--bin`.
- A plugin name that Windows keeps for a device is refused on every system, see [Create a project](#create-a-project).
- Stopping a plugin is best effort. A plugin that is not interactive runs in a job object, and the CLI sends a Ctrl-Break event and ends the job after 5 seconds, or after the `gracePeriod` of the command (up to 60 seconds), see [Timeouts and stopping](#timeouts-and-stopping).
- The plugin gets a few more variables from your environment than on other systems, such as `SystemRoot`, `TEMP` and `USERPROFILE`. The [reference](reference.md#environment-variables-your-plugin-receives) has the list.
- The CLI does not check file modes and links of installed files on Windows, because Windows uses access control lists instead, see [Security and trust model](security.md#hashes-and-the-lockfile).

## How the CLI starts your plugin

The sections below describe what the CLI does between your command line and your `main`, so you can tell where a problem comes from.

### Arguments

The CLI removes its own flags from the arguments wherever they appear: `--agent-mode`, `--debug`, `--no-color`, `--no-input` and `--tenant`, then `--json`, `--json-compact`, `--csv` and `--help`. Everything else reaches your plugin exactly as typed, in the original order, and the CLI does not check it. Everything after a bare `--` goes to your plugin untouched, including a later `--tenant`.

A manifest cannot declare a flag with one of those names, and it cannot use `-h` as a shorthand. `plugin dev validate` reports both.

The flags you list under `flags` in `plugin.json` appear in `auth0 <name> --help`, in shell completion and in `auth0 commands --detailed`. The CLI does not parse or check them. Your code does that. See [Flag metadata](#flag-metadata).

`auth0 <name> --help` and `-h` are answered by the CLI from the manifest, and they never reach your plugin. For the sample manifest the help starts like this:

```text
A plugin for the Auth0 CLI

Management API scopes:
  read:clients
Timeout: 5m
Output: --json, --json-compact, agent mode

Exit codes:
  1  The command failed, for example the API refused a call
  2  The input was not valid
  3  The check found a problem

...
```

A command that is not the root command runs as `auth0 <name> <command>`. The CLI passes the command name to your plugin as its first argument. For a command of several words, such as `report show`, it passes each word as its own argument, in order, see [Nested commands](#nested-commands). Type the command name directly after the plugin name. If a flag comes first, the CLI may not find the command. A call of a command that has the name of one of its subcommands among its arguments, before a bare `--`, is refused with the reason `plugin_ambiguous_subcommand`, because it is not clear which command was meant. Write `--flag=value`, or put the argument after `--`. See [A flag before a command name](#a-flag-before-a-command-name).

### Environment

The plugin gets a small environment, and nothing else is inherited. These variables are set for every run:

| Variable | Meaning |
| --- | --- |
| `AUTH0_PLUGIN_DOMAIN` | Address of the CLI proxy, as `host:port`. It is not the tenant domain. |
| `AUTH0_PLUGIN_MANAGEMENT_TOKEN` | A secret for this run only, which lets the plugin use the proxy. It is not an Auth0 token. |
| `AUTH0_PLUGIN_CA_CERT` | A PEM file with the certificate of the proxy. |
| `SSL_CERT_FILE`, `NODE_EXTRA_CA_CERTS` | The same certificate file, for runtimes that read these variables. |
| `AUTH0_PLUGIN_TENANT` | The tenant the run is for. |
| `AUTH0_PLUGIN_GRANTED_SCOPES` | The scopes of the running command that the session has, separated by spaces. It is advice only, see [Optional scopes](#optional-scopes). |
| `AUTH0_PLUGIN_JSON`, `AUTH0_PLUGIN_JSON_COMPACT`, `AUTH0_PLUGIN_CSV` | `true` or `false`, from the output flags. Agent mode turns `AUTH0_PLUGIN_JSON` on. |
| `AUTH0_PLUGIN_AGENT_MODE`, `AUTH0_PLUGIN_NO_INPUT`, `AUTH0_PLUGIN_NO_COLOR`, `AUTH0_PLUGIN_DEBUG` | `true` or `false`, from the global flags. |

Besides these, the plugin gets a short list of variables from your own environment, such as `PATH`, `HOME` and `TERM`, and the variables that its command declares under `permissions.env`. Names that start with `AUTH0_` are never passed through, because they belong to the CLI and its credentials. The [reference](reference.md#environment-variables-your-plugin-receives) has the complete list.

### Input, output and exit codes

Your plugin writes results to stdout and everything else to stderr. Both go straight through to the terminal. Standard input is passed on when the command is `interactive` or when standard input is not a terminal, for example when something is piped in. Otherwise the plugin gets the null device. The plugin starts in the directory where you ran `auth0`.

The CLI passes the exit code of your plugin on. When your plugin exits with a code from 1 to 255, `auth0` exits with the same code, so a script can tell a failed check from a failed call. The error has the reason `plugin_exit`. The CLI prints nothing about the exit in a terminal, because your plugin already printed its own message. In JSON and agent mode, the error on stderr carries the code as `details.exitCode`:

```json
{
  "error": {
    "code": "plugin",
    "reason": "plugin_exit",
    "message": "checkmate 0.1.0 exited with code 3",
    "details": {
      "pluginId": "auth0/checkmate",
      "version": "0.1.0",
      "exitCode": 3,
      "deniedCalls": []
    }
  }
}
```

The error is one line on stderr. It is shown here on several lines. These fields of `details` matter to a script:

- `exitCode` is the code your plugin used. For a timeout or an interrupt, it is the code that the CLI exits with.
- `deniedCalls` lists the calls that the proxy denied or that Auth0 refused during the run, see [Denied calls](#denied-calls). It is there for every run that started.

The CLI maps a code that cannot be used as an exit code. A code above 255, or a negative one, which Windows can report, is mapped into the range 1 to 255 with ((code - 1) mod 255) + 1, so that a failure never turns into success. A code that the CLI could not read exits with 1. A plugin that a signal ended exits with 128 plus the number of the signal. The CLI exits with 130 when the user interrupts it.

The starter projects use 0 for success, 1 when the command fails, 2 when the arguments are wrong and 3 when the check found a problem. List the codes your command uses under `exitCodes` in `plugin.json`. Each entry has a `code` from 1 to 255 and a `meaning`. The CLI does not use the list to decide anything, and it is not part of the approval. It does show the list: `auth0 plugin info` prints it under `COMMANDS`, the help of the command has an `Exit codes:` section, and `auth0 commands --json` has an `exitCodes` key for the command. So write the meanings for the people who run the command and the people who read the manifest.

### Timeouts and stopping

A command has a `timeout` in `plugin.json`, which is a Go duration such as `30s` or `10m`. The starter projects set `5m`. A command with no timeout gets the default of the registry index, which is 10 minutes unless the index says otherwise. A command that may run for hours or days can set `timeout` to `none` instead, which means no time limit. The user sees that on the consent screen when they approve the plugin, and Ctrl-C and `SIGTERM` still stop it. When the time is up, or when the user presses Ctrl-C, the CLI stops the plugin and everything it started:

- On macOS and Linux, a plugin that is not interactive runs in its own process group. The CLI sends `SIGTERM` to the group, and `SIGKILL` if anything is still running after 5 seconds, or after the `gracePeriod` of the command (up to 60 seconds).
- On Windows, a plugin that is not interactive runs in a job object, which is a group of processes that Windows can end together. The CLI sends a Ctrl-Break event, which is best effort, and ends the job after 5 seconds, or after the `gracePeriod` of the command (up to 60 seconds).
- An interactive plugin stays in the process group of the CLI, so that the terminal keeps working. On macOS and Linux, a timeout then stops only the plugin process itself.

A command can set `gracePeriod` in `plugin.json`, a Go duration such as `30s` that is greater than zero and at most 60 seconds, when it needs longer to stop cleanly, for example to print the ID of a job it started. It is not part of the approval. After Ctrl-C, `SIGTERM` or `SIGHUP`, the proxy stays open for the grace period, so the plugin can still call the API, for example to save its work. It closes when the plugin has stopped. A second Ctrl-C does not wait for the grace period. The CLI kills every plugin that is running, with everything each one started, and exits at once. A plugin that ignores the first request to stop can therefore not hold the terminal.

Both starter projects cancel their requests on Ctrl-C and `SIGTERM`. A run that goes over its timeout ends with the reason `plugin_timeout`. A run that was interrupted ends with `plugin_interrupted`, and the CLI exits with 130. After Ctrl-C in JSON or agent mode, the CLI prints the `plugin_interrupted` error with `exitCode` 130 and the `deniedCalls`.

## Call the Management API

Your plugin never receives a real access token. It calls the CLI proxy instead, and the proxy replaces the per-run secret with the real token.

The client is set up in one file of each starter project: `plugin/client.go` in Go, and `src/lib/env.ts` with `src/lib/client.ts` in TypeScript. The client uses the address in `AUTH0_PLUGIN_DOMAIN` and the secret in `AUTH0_PLUGIN_MANAGEMENT_TOKEN`, and it trusts the certificate in `AUTH0_PLUGIN_CA_CERT`. The Go client loads that certificate itself, because Go ignores `SSL_CERT_FILE` on macOS and Windows. Bun reads `NODE_EXTRA_CA_CERTS`, so the TypeScript project needs no extra code for it.

The proxy applies these rules to every call:

- It forwards only calls under `/api/v2/`, the Management API.
- It forwards a call only when a scope that the invoked command declared allows it. A command that declares no scopes cannot call the API.
- It uses the scopes of the command that was run, not the union of the scopes of all commands in the manifest.
- It removes secret fields, such as client secrets, from the responses.
- It refuses a call that is not in its scope table, and a path that is not in canonical form.

### Errors you can get back

A call that comes back with HTTP 403 can have two different causes, and the `errorCode` of the body tells them apart.

When the proxy itself denies a call because your command did not declare the scope, the `errorCode` is `insufficient_scope`, and the message names the scope:

```text
Plugin auth0/checkmate did not declare scope "read:clients" required for GET /api/v2/clients. Add it to permissions.scopes in plugin.json.
```

The proxy answers a call that no rule covers with `no_scope_rule`, and a path outside `/api/v2` with `forbidden_path`. These are denials of the proxy too, and none of them reaches Auth0.

Auth0 can also answer 403 itself. When the body has the `errorCode` `insufficient_scope`, the login of the user lacks a scope that the plugin declared, and the CLI counts the call as a scope problem. This happens for an optional scope that the login does not have. Log in again with the scopes that the warning of the install names. Any other 403 from Auth0 has its own code, and a scope does not fix it. The same holds for every other 4xx answer of Auth0, such as a 404 or a 429 for too many requests. The proxy passes them through to your plugin with the status that Auth0 sent, and your code decides what to do. Only the secret fields are removed from the body.

The starter projects print `error: the CLI blocked this call.`, then the message, then the command that approves the new permissions, `auth0 plugin approve <name>`, for a denial of the proxy. After the run, the CLI also prints one summary on stderr. It counts the calls that were denied, and it says separately which calls Auth0 refused for another reason:

```text
 ▸    Plugin auth0/checkmate: 1 API call was denied:
        read:users for GET /api/v2/users
      Review permissions.scopes in plugin.json.
      1 API call was refused by Auth0, not a scope problem:
        GET /api/v2/hooks: 403 hooks_not_allowed, "Hooks are not allowed for this tenant, please use Actions instead."
```

Each refused call shows the method, the path, the status, the error code and the message of Auth0, when the body has them. A call that the proxy rejected for another reason, such as a wrong `Host` header, has its own part of the summary, which says that it was rejected by the proxy and not a scope problem. The [reference](reference.md#proxy-error-codes) lists every error code that the proxy returns.

If the session is a user login, the proxy cannot renew an expired token without the user. Your plugin then gets the error code `session_expired`. A session made with client credentials is renewed for you, up to three times in one run, or at most once a minute for a command with `timeout` set to `none`. Before a run, the CLI also warns when a user login ends before the command's timeout, or always for `timeout` set to `none`. The run goes on. In agent mode the warning is not printed by itself, but it is added to the error of a run that fails. See [Session limits](contract.md#session-limits) for what the plugin should do when the session ends.

### Denied calls

In JSON and agent mode, a failed run lists the same calls in `details.deniedCalls` of the error, so a script or an agent can read them without parsing the summary. Each entry has these fields:

| Field | Meaning |
| --- | --- |
| `kind` | `scope` for a call that the proxy denied or that Auth0 refused for a missing scope, `refused` for any other 403 answer of Auth0, and `rejected` for a call that the proxy rejected for another reason, such as a wrong `Host` header or a path that is not canonical. |
| `method`, `path` | The call. |
| `scope` | The scope that would have allowed the call, for `scope` entries when it is known. |
| `status`, `errorCode`, `message` | What Auth0 answered, for a call that it refused. Not set for a call that the proxy denied. |
| `count` | How often the same call was denied in the same way. |

The list is in the order the calls first happened, and the entries of Auth0 come after those of the proxy. It holds at most 20 entries of each, and a call that does not fit is counted in the summary but has no entry. It is an empty list when nothing was denied. The key is always there in the details of a failed plugin run.

### Removed fields

The proxy removes secret fields, such as `client_secret`, before your plugin sees a response. When it removed anything, it sets the header `X-Auth0-CLI-Stripped` on the answer to your plugin, with the names of the removed members, sorted and separated by commas. The header holds at most 20 names. It holds names only, never values or paths, and every character that is not a letter, a digit, `_`, `.` or `-` is replaced by an underscore. It is missing when nothing was removed. The header is set by the proxy and never goes to the tenant.

Use it so that your plugin does not report a missing field as a missing scope or as a bug. The starter projects read it in `plugin/stripped.go` and `src/lib/stripped.ts`, and their sample commands use it to say that a field was removed on purpose.

## Scopes and permissions

Each command declares what it needs under `permissions` in `plugin.json`:

| Field | Enforced by the CLI | What it does |
| --- | --- | --- |
| `scopes` | Yes | The Management API scopes the command may use. Each scope is an object with a `name`, a `reason` and an optional `optional`. The proxy allows a call only if one of these scopes allows it. |
| `env` | Yes | Names of environment variables from the user's environment that the command may read. Names that start with `AUTH0_` are refused. |
| `hosts` | No | Hosts the plugin says it contacts. Each one needs a `reason`. |
| `files` | No | Paths the plugin says it reads or writes. Each one needs `access` (`read` or `write`) and a `reason`. |
| `secrets` | Yes | Experimental. Response fields that the proxy removes as secret and that the command asks to keep. Each one needs a `path` and a `reason`. See [Secret fields](#secret-fields-experimental). |

A scope is an object, not a string. The `reason` is shown on the consent screen next to the scope, so write it for the person who approves the plugin. It is up to 200 characters, and it cannot contain the phrase `(used if available)` in any letter case, because the consent screen adds that phrase itself. A scope name can appear once for each command.

```json
"scopes": [
  { "name": "read:clients", "reason": "Lists the applications to check their settings." },
  { "name": "read:users", "reason": "Counts the users of each connection.", "optional": true }
]
```

Hosts and files are declarations by the publisher. The consent screen says so. A plugin runs as a normal process with the permissions of the user, so it can reach hosts and files that it did not declare. Write honest reasons, because the person who approves the plugin reads them.

The consent screen shows the union of the permissions of all commands. At run time, the proxy enforces only the scopes of the command that runs.

### Optional scopes

Set `"optional": true` on a scope when the plugin still works, with less in its results, if the user's login does not have it. The consent screen marks it with `(used if available)`, and `d` shows it as `(optional)`. The install and approve commands then say that the login lacks an optional scope, and that the plugin works without it, instead of saying that its calls are denied.

An optional scope is declared to the proxy like any other, so the proxy allows the call. If the login does not have the scope, Auth0 answers the call with a 403 and the `errorCode` `insufficient_scope`, see [Errors you can get back](#errors-you-can-get-back). The CLI tells your plugin which of its declared scopes the login has, in the variable `AUTH0_PLUGIN_GRANTED_SCOPES`. The value lists the scope names of the running command that the session has, separated by spaces. It is unset when the CLI does not know the scopes of the session, and it is empty when the session has none of them. Your plugin can read it to skip a call that it knows Auth0 would refuse, and it must treat the value as advice only. It never carries a token, the scopes are those of the session when the run starts, and the proxy and Auth0 still decide every call. Your code has to handle the `insufficient_scope` answer anyway.

An optional scope is part of what the person approves. Adding or removing the flag counts as a change of permissions, and the person approves the plugin again.

### Field scopes

Some scopes only show more fields of a call that another scope already allows. For example, a scope can add the options of a connection to the answer of the call that lists connections. The registry knows which scopes work like this. You declare such a scope in `permissions.scopes` in the same way as any other. There is no field scope key in the manifest. The consent screen lists the scopes that the registry marks as field scopes under `More fields`, apart from the scopes that open calls on their own. A field scope allows only the calls that list it in the scope table, so declaring it does not open any other call. In a dev policy, you write that as `fieldScopes` on a rule, see [The dev policy](#the-dev-policy).

### Secret fields (experimental)

The proxy removes secret fields, such as `client_secret` and `encryption_key`, from every response, so a plugin never sees them. Most plugins never need one. Some checks do. A check of token encryption, for example, has to know whether an API has an encryption key at all, and the only way to know is to see the field. A command can ask to keep one such field with `permissions.secrets`:

```json
"secrets": [
  {
    "path": "$.resource_servers[*].token_encryption.encryption_key",
    "reason": "The token encryption check needs to see that a public encryption key is configured for an API. It reads only whether the key is present, never its content."
  }
]
```

Use it only when the command cannot do its work without the real value. This feature is experimental. The plugin catalog reviews or refuses plugins that ask for it. Some rules help you to keep the request small and easy to approve:

- Ask for one exact place and not a whole object. Keeping a member does not keep the members below it, and a member of the same name at another place stays removed.
- Declare the path on the command that needs it. The proxy keeps the field for runs of that command only, so another command of your plugin never gets it.
- Write the reason for the person who approves the plugin. The consent screen lists the paths first, under `Secret fields`, and `d` shows them again under `Secret paths`.
- Read only what you must. Say in the reason what the plugin does with the value, and do not log it, print it or put it in a report.
- A command has at most 10 paths. The syntax of a path is in [Secret fields by path](#secret-fields-by-path), and the fields of an entry are in the [reference](reference.md#secret-paths).

A path only has an effect when the secret fields that apply would remove it. In a linked build, those are the built-in names and the ones in your dev policy. `plugin dev validate` tells you when a path would not be removed anyway, and when it cannot be used. See [Warnings](#warnings). The paths and their reasons are part of the approval, so adding, removing or changing one asks for a new `plugin approve`.

## Add a command

For Go:

1. Copy `commands/clients.go` to `commands/<name>.go`. Change the name, the help text and the code in the run function, and keep the call to `Register` in `init`.
2. Add the command to `commands` in `plugin.json`, with its description and the scopes it needs.
3. Rebuild.

For TypeScript:

1. Copy `src/commands/clients.ts` to `src/commands/<name>.ts`. Change the name, the help text and the code in `run`.
2. Import it in `src/commands/index.ts` and add it to the list.
3. Add the command to `commands` in `plugin.json`, then rebuild.

A command whose name is not the name of the plugin runs as `auth0 <name> <command>`. Declare its flags in the code and list them under `flags` in `plugin.json`. Both starter projects read `--json` and the other output settings from the environment, so the command only chooses between printing JSON and a table.

### Nested commands

A command name can have up to three words, such as `scan`, `scan secrets` or `report show`. Each word is a lowercase letter followed by lowercase letters, digits or hyphens, and the words are separated by exactly one space. The command list in the manifest is flat. `scan` and `scan secrets` are two entries, and neither needs the other. The root command, whose name is the name of the plugin, is a single word.

```text
auth0 checkmate                 the root command
auth0 checkmate report show     the command named "report show"
```

A word that has no entry of its own, such as `report` above, is a help node. It exists only to hold the commands below it. `auth0 checkmate report` shows its own help, with the list of the commands below it, runs nothing, and needs no approval. The help of a word like this is not the help of the top command of the plugin:

```text
This command only groups the commands below it. Run one of them.

Usage:
  auth0 checkmate report <command> [flags]

Available Commands:
  show        Show one client of the tenant

Flags:
  -h, --help   Help for report.

Global Flags:
      --agent-mode      Output JSON, disable prompts and colors.
                        Auto-enabled for AI agents; set
                        AUTH0_AGENT_MODE=false to disable.
      --debug           Enable debug mode.
      --no-color        Disable colors.
      --no-input        Disable interactivity.
      --tenant string   Specific tenant to use.

Use "auth0 checkmate report <command> --help" for more information about a command.
```

It shows the same help when you run it without `--help`. `auth0 checkmate report show --help` shows the help of that command, with its scopes, timeout and exit codes. A word that does have an entry, as the plugin name does, runs that command.

The CLI passes every word of the name to your plugin as its first arguments, in order, so your plugin finds its command from the start of its arguments. When two names both match the start of the arguments, such as `report` and `report show`, the longer one wins. Both starter projects do this in their command registry. Type the words directly after the plugin name. A flag before the command name can make the call ambiguous, as the next part explains.

#### A flag before a command name

The CLI looks for the command after the flags that it knows. It does not know the flags of your plugin, and an unknown flag takes the next word as its value. In `auth0 checkmate --flag report`, the word `report` is then the value of `--flag`, and the root command would run with the arguments `--flag report`. A plugin that reads its arguments by the command words, as both starter projects do, would then run the `report` command, with the permissions that the person approved for the root command and not for `report`. The commands of one plugin have different scopes, so this must not happen.

The CLI therefore refuses the call, before the plugin starts, with the reason `plugin_ambiguous_subcommand`:

```text
===  error

 ▸    "report" is a command of auth0 checkmate, but it comes after a flag, so it cannot be told from the value of that flag. Type the command first (auth0 checkmate report ...), write the value of the flag as --flag=value, or put the argument after --.
```

The rule applies to every command that runs and has commands directly below it. That is the root command, and also a command such as `scan` that has `scan secrets` below it. It applies when an argument before a bare `--` has the name of one of those commands. The commands further down do not count, because a command between them and this one has to be named first. To fix a refused call:

- Type the command first, as in `auth0 checkmate report --flag value`.
- Join the flag and its value, as in `--flag=value`, so that the value is not a separate word.
- Put the argument after a bare `--`. Everything after it goes to your plugin untouched, and the CLI does not read it as a command.

### Flag metadata

A flag that you list under `flags` has a `name`, a `type` (`string`, `bool`, `int`, `float` or `stringArray`) and a `description`. It can also have these fields:

| Field | Meaning |
| --- | --- |
| `default` | The default value, written as text. A required flag and a `stringArray` flag cannot have one. |
| `enum` | The values that the flag allows, written as text. A `bool` flag cannot have one. |
| `required` | `true` when the user must pass the flag. A `bool` flag cannot be required. |
| `shorthand` | One letter for the short form, used as `-x`. `-h` is the CLI's own. |

The CLI shows this metadata and does not use it for anything else. `auth0 <name> --help` prints the default, the allowed values and `(required)` next to the flag, shell completion offers the values of `enum`, and `auth0 commands <name> --detailed --json` lists the flags with their `default`, `enum` and `required` values. The CLI does not check the flags before it starts your plugin. It does not apply a default, reject a value that is not in `enum`, or refuse a call that lacks a required flag. Your code does all of that, so a plugin that gets `--format xml` still starts, and must report the problem itself.

```text
Flags:
      --format string   How to print the result: table or json. (one of:
                        table, json) (default "table")
```

### Output modes

A command states which output modes it supports, under `output`:

- `output.json: true` allows `--json` and `--json-compact`.
- `output.csv: true` allows `--csv`.
- `output.agentMode: true` allows the command to run in agent mode.

When a user asks for a mode that the command did not declare, the CLI refuses before it starts the plugin, with the reason `plugin_output_unsupported`. A manifest with no `output` block declares nothing, so `--json` and agent mode are both refused. The starter projects declare `json` and `agentMode`.

### Interactive commands

A command with `interactive: true` needs a terminal. The CLI refuses it with the reason `plugin_interactive` when `--no-input` is set, in agent mode, and when standard input or output is not a terminal.

## Check the manifest

`auth0 plugin dev validate` checks `plugin.json` the way the registry checks a plugin when it is published. It works offline, takes a directory or a file (the default is the current directory), and exits with 1 when it finds a problem.

```sh
auth0 plugin dev validate
```

```text
 ▸    The plugin manifest is valid.
```

It prints every problem, with the path of the field, not only the first one. Problems against the JSON schema come first. The checks that the schema cannot express run only when the schema check passes, so fix the fields that are listed and run the command again.

```text
  PATH                                 PROBLEM
  commands[0].flags[0].name            flag "json" collides with a flag owned by the CLI
  commands[0].permissions.env[0].name  "AUTH0_DOMAIN" uses a prefix reserved by the CLI (AUTH0_)

===  error

 ▸    The plugin manifest has 2 problems.
```

A schema problem reads like this. The long patterns are shortened here with "...":

```text
  PATH                 PROBLEM
  commands[0].timeout  'soon' does not match pattern '^(none|([0-9]+(\\.[0-9]+)?(ns|us|ms|s|m|h))+)$'
  owner.bugs           'http://example.com/issues' does not match pattern '^https://...'
  version              'v1.0' does not match pattern '^(0|[1-9][0-9]*)\\....'
```

The CLI also refuses a plugin ID whose name is the name of a core command:

```text
  PATH  PROBLEM
  id    auth0 already has a command named "apps". Plugin names cannot shadow core commands
```

If a `dev-policy.json` sits next to `plugin.json`, the command checks it as well. The file must be valid, every scope that a command declares must have a rule, and every rule must allow at least one scope that the manifest declares. Problems in the file are listed with the path `dev-policy.json`. When all of the problems are in that file, the error says "the dev policy has N problems". A directory with no `dev-policy.json` is not a problem here. The command checks the `dev-policy.json` next to `plugin.json`, not a file that you gave to `dev link` with `--policy`.

With `--bin <file>`, the command also checks that the executable exists and can run. With `--json`, the result is printed on stdout. A valid manifest and an invalid one have the same shape:

```json
{
    "valid": false,
    "problems": [
        {
            "path": "--bin",
            "message": "stat ./checkmate: no such file or directory"
        }
    ],
    "warnings": []
}
```

On failure the process exits with 1, and the error carries the reason `plugin_manifest_invalid`. With `--json`, that error is printed on stderr, and its `details.problems` list holds the same problems as the `problems` list on stdout.

### Warnings

A warning does not make the manifest invalid, and the exit code stays 0. Warnings go to stderr, and with `--json` they are also in the `warnings` list of the result.

- A declared scope that allows no route is reported as `scope <scope> allows no route in the scope table or the dev policy`. The check runs only when the directory has no usable dev policy and your CLI has a copy of the scope table that it downloaded before. Nothing goes to the network for it, and there is no warning when there is no copy.
- A command that declares `permissions.secrets` gets one warning for the command, `<command>: permissions.secrets is experimental. The plugin catalog reviews or refuses plugins that ask to keep secret fields.`
- A secret path that the secret fields that apply would not remove gets a warning, because keeping it has no effect: `commands[0].permissions.secrets[1].path: $.foo.bar is not removed by the secret fields that apply, so keeping it has no effect. The registry may remove other fields than the dev policy.` The fields that apply are the built-in names and those of the `dev-policy.json` next to `plugin.json`. The registry may remove other fields, so this is advice.

A secret path that is not valid is a problem and not a warning. The schema reports a path that does not start with `$.` or `$[*]` or that does not end in a name, and `plugin dev link` refuses such a manifest too. `plugin dev validate` also applies the checks of the registry to the path, such as the number of steps. Run it before you link, because a run stops with `plugin_secret_invalid` when the proxy cannot use a path.

```text
  PATH                                     PROBLEM
  commands[0].permissions.secrets[0].path  'client_secret' does not match pattern '^\\$(\\[\\*\\])*\\.[A-Za-z0-9_-]+((\\[\\*\\])*\\.\\.?[A-Za-z0-9_-]+)*$'
```

## Print the catalog record

`auth0 plugin dev record <dir>` prints the record that the registry catalog needs for the version in a directory. It is built from `plugin.json` with the same code that the consent screen and the install use, so the record cannot disagree with the plugin. It works offline, writes nothing, and fails with the same error as `plugin dev validate` when the manifest has a problem. The output is always one JSON document, so the command has no `--json` flag:

```sh
auth0 plugin dev record ./checkmate > record.json
```

```json
{
  "id": "auth0/checkmate",
  "version": "0.1.0",
  "platforms": [
    "darwin-arm64",
    "darwin-x64",
    "linux-x64",
    "linux-arm64",
    "linux-x64-musl",
    "linux-arm64-musl",
    "windows-x64"
  ],
  "permissionsHash": "sha256:847b1822505846bd558303027939cc45b4d103ab99948438bf1807103b699739",
  "permissions": {
    "scopes": [
      {
        "name": "read:clients",
        "reason": "Reads clients through the Management API to run the example check."
      },
      {
        "name": "read:clients",
        "reason": "Reads clients through the Management API to show one client in the example report."
      }
    ],
    "hosts": [],
    "files": [],
    "env": []
  },
  "commands": [
    {
      "name": "checkmate",
      "interactive": false
    },
    {
      "name": "report show",
      "interactive": false
    }
  ]
}
```

The record holds the ID, the version, the platforms, the permissions, the commands with their `interactive` value, and the permissions hash, and it holds `engines` when the manifest has it. It has no artifacts, because they come from the build and the archive. Listing the plugin in the catalog is a separate step, see [Status](index.md#status).

## Run the checks of the starter project

The starter projects have tests and a lint or typecheck step. For Go, run `make test` and `make lint`. For TypeScript, run `bun test` and `bun run typecheck`. On a new project, all of them pass. The CI of the starter runs the tests and the build on Linux, macOS and Windows for every pull request, and again before every release.

## Next

- [Releasing a plugin](releasing.md) explains the release command and the release workflow of the starter project.
- [Plugin contract](contract.md) says what a plugin can rely on when the CLI runs it.
- [Reference](reference.md) lists every field of `plugin.json`, every variable, every path and every reason code.
- [Security and trust model](security.md) explains what the CLI protects and what it cannot.
