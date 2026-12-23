---
title: Security and trust model
parent: Plugins
nav_order: 6
layout: default
---

## What this page covers

This page explains what a plugin can reach, what the CLI checks before every run, and what it does not protect against. Read it before you install a plugin on a machine that holds production credentials, and before you publish one.

The Auth0 CLI is the only supported way to start a plugin. It checks your approval and gives the plugin a proxy session. Running the plugin binary directly skips those checks and gives it no Auth0 access.

Plugins are Experimental and ship in beta builds of the CLI, so the checks and file formats described here can change between releases.

## The short version

- A plugin is a native program that runs as your user on your machine. The CLI controls which Auth0 calls it can make, but it does not run the plugin in a sandbox.
- The CLI never gives a plugin your access token or your client secret. The plugin calls a local proxy, and the proxy adds the token.
- Each command gets only the scopes that the command declares, and the proxy refuses every other call.
- A plugin runs only on a tenant that a person approved, with the permissions that person saw.
- Plugins can still read the files you can read and send data to any host. The CLI does not stop that, so install only plugins you trust.

## What the CLI checks before a run

Every run of `auth0 <plugin>` goes through the same checks, in this order. A check that fails stops the run before the next one starts, and nothing from the plugin runs.

1. Plugins are not turned off on this machine (`AUTH0_CLI_PLUGINS_DISABLED`).
2. When the environment fixes the tenant (`AUTH0_CLI_AUTH_MODE=env`), a `--tenant` that you pass matches `AUTH0_DOMAIN`.
3. The installed executable and `plugin.json` still match the hashes in the lockfile.
4. The registry index is current enough to run from, and it does not revoke this version. A build linked in dev mode skips this check and runs against its dev policy instead, see [Dev mode and the dev policy](#dev-mode-and-the-dev-policy).
5. The command can run the way it was called. An interactive command needs a terminal, and the output you asked for must be declared.
6. The tenant approved the permissions of this plugin.
7. Only now does the CLI open a session. The session must be for the approved tenant.

The CLI checks the executable and manifest a second time after the session is open, because a login can take a while. If either changed in between, the run stops.

## The registry, signatures and keys

The registry is a signed index that lists each plugin, its versions, the platforms it builds for and the permissions each version asks for. The registry is a TUF repository (The Update Framework), and the index is its one signed file.

- The registry uses four roles: root, targets, snapshot and timestamp. There are no delegations, and the repository uses consistent snapshots, which means every signed file except `timestamp.json` has a version number or a hash in its name.
- The production root has 3 root keys, and 2 of them must sign a new root. The targets, snapshot and timestamp roles each have 1 key, and 1 signature is enough.
- The signed files expire. The root is valid for 365 days, the targets and snapshot files for 90 days, and the timestamp for 7 days.
- One `root.json` is built into the binary. It is the starting point of trust, and it must be signed by its own root keys. No environment variable or config file can add or replace it. A registry mirror serves files, but the CLI still checks them against this root.
- The targets file lists `index.json` with its length and SHA-256 hash. The CLI downloads the index and refuses it unless it has that length and hash. Every plugin, revocation and deprecation ID in the index must start with `auth0/`, the name of the registry, so an index cannot speak for another registry.
- Metadata or an index that fails a signature, threshold, hash or length check is refused, and the CLI never falls back to an unverified copy.
- The index has its own expiry date and version. An expired index is refused.
- The CLI remembers the newest index version it accepted, and it refuses an older one. It also refuses metadata that is older than what it has already seen, so a copy of an old index cannot roll your machine back to a version that was since revoked.
- Revoked versions are listed in the index. A revoked version does not run, and the CLI stops it at the next index refresh.

A build of the CLI that has no root built in cannot verify any index. The plugin commands that need the registry stop with the reason `plugin_registry_no_root` and a message that ends in `no trusted registry keys are embedded in this build`. Updating the CLI to a release that has the root fixes it.

### Root rotation

The registry can replace the keys of any role without a new CLI release. To do that, it publishes a new version of the root. The new root must be signed by enough keys of the previous root and by enough keys of its own, so that nobody can install keys without the old keys agreeing. The registry keeps every version of the root. On its next refresh, the CLI walks from the root it has to the newest one, checks each step, and stores the roots it accepted. This works for the targets, snapshot and timestamp keys and for the root keys.

### Recovery from a stolen online key

The CLI refuses an index with a lower version than the highest it accepted, so a thief who holds the key of the targets role could sign an index with a version so high that no honest index is ever newer. The registry recovers by replacing that key in a new root, which the root keys sign, so the thief cannot prevent it. After the CLI has walked to that root, it accepts a lower index version once, because the highest version on record was accepted under a key that the registry no longer vouches for. Metadata that the replaced key signed does not verify against the new root, so it cannot be served again. The CLI also remembers the newest root it accepted and refuses an older one.

The thief's index cannot put this off for long. Whatever check interval an index asks for, the CLI looks for a newer index once the saved one is 7 days old. A stolen root key is a different case: a thief who has enough root keys to sign a root can only be shut out by a new CLI release with a new root built in.

### Offline use and the saved copy

The CLI keeps the last verified index on disk, and installed plugins can keep running from it when the registry cannot be refreshed.

- The CLI does not trust the saved copy just because it is there. Each time it reads the saved copy, and without the network, it checks the chain of roots from the root built into the CLI, the signatures of the targets file, and the length and hash of the index. It then checks the schema, the expiry of the root, the targets file and the index, and that the index is not older than the newest one it accepted. Only the expiry of the timestamp and of the snapshot file is not checked at that point, because those files are short lived and there is no network to renew them. Signatures are always checked.
- When a refresh fails because the registry cannot be reached, because it serves older metadata or an older index, because another auth0 process holds the lock of the cache, or because the timestamp it serves has expired, the CLI keeps using the last verified index. It shows a warning with the age of the index.
- The time of the last refresh does not move in those cases. After 7 days without a good refresh, installed plugins stop until the index is refreshed. The signed index can set another number of days with `offlineGraceDays`, and 7 is the default.
- A run does not stop at once when the saved copy has expired, is missing or no longer verifies. It first tries to refresh the index when the registry can be reached, and it is refused only when that fails.
- A signature, threshold, hash or length failure never falls back to the saved copy. An expired root, snapshot or targets file does not either, and neither does a cancelled command.

## Hashes and the lockfile

Nothing is unpacked or made executable until its SHA-256 hash matches the signed index.

- Downloads come only from `github.com`, `objects.githubusercontent.com` and `release-assets.githubusercontent.com`, over HTTPS on port 443. The CLI checks the host again on every redirect.
- The download size is capped. The default cap is 256 MiB, and the index can set a different one.
- An archive must hold exactly two files: the executable, named after the plugin (`checkmate`, or `checkmate.exe` on Windows), and `plugin.json`. Directories, links, duplicate names and names with path separators or `..` are refused.
- A plugin name that Windows keeps for a device, such as `con`, `nul`, `com1` or `lpt1`, is refused on every system, because the name is also a directory name in the plugin store.
- `plugins.lock.json` records the hash of the executable, the hash of `plugin.json`, the hash of the archive, the permissions hash, the active version and the pin. It is written with mode `0600`.
- Before every run the CLI hashes the executable and `plugin.json`. The installed manifest is also refused when one of its keys differs from a known field name only in letter case. It also refuses a file that is a symlink, a file with more than one hard link, or a directory on the path that anyone else can write to. On Windows the CLI skips the mode and link checks, because Windows uses access control lists instead.

If you see a message that the installed copy "no longer matches what was verified", the file changed after the install. Reinstall the plugin with `auth0 plugin install <name>`.

## Consent for each tenant

Before a plugin first runs on a tenant, a person has to approve its permissions for that tenant. The approval is recorded in `approvals.json`, with mode `0600`. The CLI refuses that file when a group or other users can write to it, or when another user owns it (Unix). A file owned by root is accepted too. `output.agentMode` is not part of the permissions hash. It only decides whether the plugin may run in agent mode, so changing it in an update does not ask for consent again. The scopes, hosts, files and secrets are in the hash, so an update cannot reach anything new without a new approval.

- An approval is keyed to the tenant, the plugin and a hash of the permissions: the scopes with their reasons and whether each is optional, the hosts, files and environment variables, the secret paths with their reasons, and each command's name and whether it is interactive. The version is not part of the key. A new release with the same permissions does not ask again.
- A release with different permissions asks again. The update screen shows only what changed, and the old version stays active until the person approves.
- Only a person at a terminal can approve, and the prompt is shown only there. Agent mode, `--no-input` and a session without a terminal all refuse to approve. `auth0 plugin approve` refuses in agent mode too.
- CI can pin the permissions hash with `AUTH0_CLI_PLUGIN_APPROVALS`, for example `auth0/checkmate@sha256:<hash>`. A pin is read strictly and held in memory for the run. The CLI never writes a pin to disk.
- Logging out of a tenant deletes that tenant's approvals before it removes the tenant. Uninstalling a plugin deletes its approvals on every tenant.

## Scope enforcement through the loopback proxy

Loopback means this machine only. For each run the CLI starts a proxy on `127.0.0.1`, an address that only programs on your machine can reach, at a random port. The proxy has a new self-signed certificate, valid for `127.0.0.1` only, and a new random secret. The plugin gets the proxy address as `AUTH0_PLUGIN_DOMAIN` and the secret as `AUTH0_PLUGIN_MANAGEMENT_TOKEN`. The plugin's SDK sends the secret as its bearer token, and the proxy swaps in the real token before it forwards the call.

The proxy denies every call unless all of these hold:

- The path is already in canonical form, which means one plain spelling of the path, and it starts with `/api/v2`. The proxy never repairs a path. A path with dot segments (`.` or `..` between slashes), encoded slashes (`%2F`), encoded dots (`%2E`) or other escapes is refused with `bad_request`. A canonical path outside `/api/v2` returns `forbidden_path`.
- The method is `GET`, `POST`, `PUT`, `PATCH` or `DELETE`. Any other method returns `method_not_allowed`.
- The endpoint is in the scope table in the signed index. An endpoint that is not in the table returns `no_scope_rule`. For a linked build in dev mode, the table is the rules of its dev policy.
- One of the scopes that allow the endpoint is among the scopes of the command you ran. A rule lists scopes in `anyOf`, and it can list field scopes, which allow only the endpoints that list them. If none is declared, the proxy returns a 403 with `insufficient_scope` and names the scope to add.

The scopes come from the command that runs, not from the whole plugin. The consent screen shows the union of all commands, but a call to one command cannot use the scopes of another. An optional scope is declared like any other, so the proxy allows its calls. If the login does not have it, Auth0 refuses the call, see below.

Other protections on the proxy:

- Only `Accept`, `Content-Type`, `User-Agent`, `Auth0-Client` and `Idempotency-Key` are forwarded. The plugin's `Authorization` header and cookies are dropped.
- The proxy adds `auth0-cli-plugin/<owner>.<name>` to the `User-Agent`, after the value of the plugin, so tenant logs show which plugin made a call. For `auth0/checkmate` it is `auth0-cli-plugin/auth0.checkmate`.
- A response must be JSON for the proxy to inspect it. Other responses return `unsupported_response`, or the status of an error answer, with that code. A response larger than 32 MiB is refused.
- The proxy does not follow redirects. A redirect from the tenant returns `upstream_redirect`.
- The proxy refreshes an expired token at most three times in one run. A command with `timeout` set to `none` has no time limit, so it is refreshed at most once a minute instead. A call that needs another refresh sooner gets a `503` with a `Retry-After` header, so the plugin can wait and try again. In a run with no time limit, a refresh that failed in a way that may pass gets the same answer. In a run with a time limit, a refresh that failed gets a `502` with the code `upstream_failed`. After five failed refreshes in a row in a run with no time limit, the plugin gets `session_expired` instead.
- A user login cannot be renewed silently. The proxy returns `session_expired` and tells the plugin, and you, to run `auth0 login`.
- A renewal in a long run saves only the new token of the tenant, so changes that other commands made to the config file in the meantime are kept. When you log out of the tenant during the run, the proxy does not renew the session, and the plugin gets `session_expired`.
- A 4xx answer of Auth0 reaches the plugin with its status, except a 401. A 403 with the error code `insufficient_scope` means that the login lacks a scope, and the CLI counts it as a scope problem. A 403 with another code is passed through and is reported as a refusal that is not a scope problem. Other 4xx answers, such as a 404 or a 429, are passed through and are not listed. A 401 is never passed through. The proxy renews the token and sends the call again once, and when that does not work the plugin gets `session_expired` or `upstream_failed`, as described above. In agent mode, the failed run lists the denied and refused calls in `details.deniedCalls`.

## Secret fields are removed

Before a response reaches the plugin, the proxy removes the members that the signed index lists as secret. The index lists them in two ways, in the `secretFields` of format version 2. `anywhere` holds names that are removed at any depth in the JSON, and the match ignores case. A client secret, for example, is removed even when the plugin asks for it by name. `paths` holds patterns that point at one place in the response, such as `$[*].options.bindPassword`, for names that are harmless in most places and secret in one. The lists live in the index, so they can grow without a CLI release.

A member is removed with its value and is not set to `null`. The proxy tells the plugin which fields it removed in the response header `X-Auth0-CLI-Stripped`, as a sorted list of names without duplicates. The header holds names only, never values or paths, with at most 20 names, and the proxy never sends it to the tenant. A plugin can use it to tell a field that was removed on purpose from a field that is missing for another reason.

A linked build in dev mode uses the built-in names plus the ones in its dev policy, in the same two forms.

### Secret fields that a command keeps

This part is experimental. A command can ask to keep a secret field when its check needs the real value, with an entry under `permissions.secrets` in its manifest. Each entry has a `path`, which is a secret path pattern such as `$.resource_servers[*].token_encryption.encryption_key`, and a `reason`. [Reference](reference.md#secret-paths) has the rules.

- The proxy keeps the member at that path for runs of that command only. The plugin then gets the real value. Another command of the same plugin, and every other plugin, still gets the field removed. A member below the kept one, and a member of the same name at another place, are still removed.
- The request is part of the approval. The consent screen lists the paths first, under `Secret fields`, with the reason of each, and `d` shows them again under `Secret paths`. A sentence above the paths says that the CLI otherwise removes these fields from responses. A new version that adds a path asks for a new approval, and the update screen names the added path as a secret field.
- A person who approves should read these reasons with the most care. A plugin that gets a secret value can send it anywhere that its process can reach, and the CLI cannot stop that. See [What a plugin can still do](#what-a-plugin-can-still-do).
- The manifest allows at most 10 paths for a command. The run does not start when the proxy cannot use a path, and the reason is `plugin_secret_invalid`.

## Dev mode and the dev policy

A plugin that an author links with `auth0 plugin dev link` is a local build that is in no registry, so there is no signed scope table for it. In dev mode (`AUTH0_CLI_PLUGIN_DEV_MODE=true`), the CLI reads a local `dev-policy.json` instead. The file sits next to `plugin.json`, or it is the file that was given with `--policy`. It holds the rules that say which Management API calls each scope allows, and optional extra secret field names.

- The plugin author writes the rules, so in dev mode the author defines what each declared scope allows. The file is not signed.
- The proxy applies the rules in the same way as the rules of the registry. A call that no rule matches is denied, and the built-in secret fields (`client_secret`, `signing_keys`, `encryption_key` and `private_key`) are always removed. The file can add names and paths but cannot remove these.
- There is no permissive default. A linked build with no dev policy at the path its link uses, or with a file that cannot be used, does not run. When the link was made with `--policy <file>`, that file is the dev policy instead of `dev-policy.json`.
- The approval of a linked build covers the exact bytes of the file as well as the permissions in `plugin.json`. A change to the file, including one that the plugin makes itself, stops the next run until a person approves it again. A valid edit gives `plugin_not_approved`, and an edit that makes the file unusable gives `plugin_dev_policy_invalid` first.
- `auth0 plugin approve` prints every rule of the file before it asks, with its scopes and field scopes, and the extra secret fields that the file removes from responses. It warns about rules that match any resource, and about a write rule that any `read:` scope allows, whether it is one of the alternatives or a field scope. This is how the person who approves sees what the build can do.
- The file is read only for a linked build. An installed plugin or a plugin from the registry never reads `dev-policy.json`, and it still needs the signed registry index.
- The `dev-links.json` file and the plugins directory follow the same rules as `approvals.json`. `plugin dev link` does not change the permissions of a plugins directory that already exists. It creates a missing one with mode `0700`, and it refuses an existing directory that a group or other users can write to, or that another user owns (Unix). A directory owned by root is accepted too. Every ID in `dev-links.json` must be a valid plugin ID, `registry/name`.
- A linked build can keep secret paths too, with `permissions.secrets`. The proxy removes the built-in names and those of the dev policy, so a path can only keep a field that one of them removes. `plugin dev validate` warns when a path is not removed by the secret fields of the dev policy next to the manifest, because keeping it then has no effect. The registry may remove other fields than the dev policy does, so the warning is advice.
- A tenant has one approval for each plugin, so approving the linked build replaces the approval of an installed copy of the same plugin on that tenant.

Do not approve a linked build that you did not build or review yourself. Dev mode is meant for the machine of the author. Leave it off on machines where you only run installed plugins.

## What the plugin environment contains

A plugin does not inherit your environment. It gets a short list of variables, and nothing else.

- The base list: `PATH`, `HOME`, `LANG`, `LC_ALL`, `LC_CTYPE`, `TERM`, `TMPDIR`, `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY`, and the lowercase forms of the proxy variables. On Windows the list also has `SystemRoot`, `TEMP`, `TMP`, `USERPROFILE`, `APPDATA`, `LOCALAPPDATA`, `PATHEXT` and `ComSpec`.
- The proxy and certificate variables: `AUTH0_PLUGIN_DOMAIN`, `AUTH0_PLUGIN_MANAGEMENT_TOKEN`, `AUTH0_PLUGIN_CA_CERT`, `SSL_CERT_FILE` and `NODE_EXTRA_CA_CERTS`. The last two point to the run's CA file, so the usual SDKs trust the proxy.
- The CLI flags, as `AUTH0_PLUGIN_TENANT` and one `AUTH0_PLUGIN_<FLAG>` for each CLI flag, such as `AUTH0_PLUGIN_JSON` or `AUTH0_PLUGIN_AGENT_MODE`.
- `AUTH0_PLUGIN_GRANTED_SCOPES`, which lists the declared scopes of the running command that the session has. It holds scope names only and never a token. It is advice for the plugin, and the proxy still decides every call from the scopes that the command declared.
- The variables that the command declares in `permissions.env`. The manifest rejects any name that starts with `AUTH0_`, and the runner drops those names too.

The plugin never receives `AUTH0_CLIENT_SECRET`, `AUTH0_API_TOKEN`, the real access token, or any other `AUTH0_` variable from your shell. The loopback addresses are added to `NO_PROXY`, so the plugin reaches the proxy directly, even when you have a corporate proxy set.

## Timeouts and the process tree

Each command has a timeout. The default is 10 minutes, and the manifest can set its own, or `none` for a command with no time limit. A command set to `none` only stops when you press Ctrl-C or the CLI gets SIGTERM. When the timeout passes, or when you press Ctrl-C or the CLI gets SIGTERM:

- On macOS and Linux, a plugin that is not interactive runs in its own process group. The CLI sends SIGTERM to the whole group, waits 5 seconds, or the `gracePeriod` of the command (up to 60 seconds), and then sends SIGKILL. Helper processes that the plugin started go down with it.
- On Windows, the plugin and everything it starts belong to a job object. The CLI ends the job object. Stopping on Windows is a best effort attempt.
- An interactive command stays in the CLI's process group, so the terminal keeps working. On macOS and Linux a timeout then stops only the plugin process itself.
- The proxy closes after every run, including a failed one, and its secret and certificate stop working at that point. After Ctrl-C, SIGTERM or SIGHUP it stays open for the grace period, so the plugin can still call the API to save its work.

A plugin that times out or is interrupted ends with the reason `plugin_timeout` or `plugin_interrupted`. The CLI exits 1 after a timeout, and 130 when you pressed Ctrl-C. In JSON and agent mode, Ctrl-C prints the `plugin_interrupted` error too, with `exitCode` 130 and the `deniedCalls`. A second Ctrl-C does not wait for the grace period. The CLI kills every running plugin and everything it started, and exits at once. A plugin that exits by itself with a non-zero code ends with `plugin_exit`, and the CLI exits with the same code.

## What a plugin cannot do

- Be handed your access token or client secret by the CLI. The proxy keeps the token, and the plugin gets only a secret that works for one run and is gone when the run ends. A plugin can still find a token in other ways, see [What a plugin can still do](#what-a-plugin-can-still-do).
- Call an endpoint that is not in the scope table, or that the scopes of the running command do not allow.
- Call a path outside `/api/v2`, such as the token endpoint.
- Read a secret field from a response, such as a client secret.
- Run on a tenant that nobody approved, or run on a session for a different tenant than the one approved.
- Run with a binary or manifest that changed after the install, or run a version that the index revoked.
- Keep calling the tenant after the run ends, because the proxy and its secret are gone.

## What a plugin can still do

A plugin runs as you, with your permissions. These limits are real, and the CLI does not stop them today:

- It can read and write any file that you can read and write. The `files` entries in the manifest are declarations that the consent screen shows, and the CLI does not enforce them.
- It can send any data it can read to any host. The `hosts` entries are declarations too, and the CLI does not enforce them.
- Because it runs as you, it could read the credentials that the CLI stores in the operating system keyring, or run `auth0` commands with your saved login. A plugin that does this would bypass the proxy. Review of the plugin before it is published is the main control against this.
- When no keyring is available, the CLI keeps the access token in plain text in `config.json`, and a plugin runs as the same user, so it can read that file.
- With `AUTH0_CLI_AUTH_MODE=env`, the credentials are in the environment of the CLI, and a process of the same user may be able to read that environment, for example through `/proc` on Linux.
- Anything it prints goes straight to your terminal. The CLI does not filter the output of a plugin.

Tokens scoped to a single run, with only the scopes that run needs, are planned. With them, a plugin would no longer use the same kind of session as the CLI. Until then, the proxy and the declared scopes are the limit.

## Telemetry

The CLI sends a usage event for plugin activity, unless you turn analytics off with `AUTH0_CLI_ANALYTICS=false`. The events are `CLI - Plugin - Run`, `Install`, `Update` and `Uninstall`.

The events carry:

- The plugin name, without the registry, and the plugin version.
- The CLI version, the operating system and the CPU architecture.
- For a run, whether it succeeded. For a failed run, the reason code of the CLI, or `other` when the code is not one of the known plugin codes. The exit code of the plugin is not sent.
- The install ID that the CLI sends with its other events.

The plugin events never carry the arguments, the flags, the tenant name, the output of the plugin, file paths, or any token or secret.

The commands `auth0 plugin install`, `auth0 plugin update` and `auth0 plugin uninstall` also send the regular usage event that every other CLI command sends. That event includes the tenant name when the CLI knows it, and the output format. A run of a plugin command sends only the plugin event.

The CLI sends nothing for a plugin that comes from a registry other than the built-in one, for a linked build from `plugin dev link`, or for a run that stops before the installed files are verified. A debug build with no version does not send events either.

## Reporting a problem

- For a security problem in the Auth0 CLI, do not open a public GitHub issue. Report it through the [Auth0 Responsible Disclosure Program](https://auth0.com/responsible-disclosure-policy), as the [README](https://github.com/auth0/auth0-cli#vulnerability-reporting) describes.
- For a problem with a plugin, use the bug link in that plugin's `owner.bugs` field. The author of the plugin owns the fix.
- For a bug in the CLI that is not a security problem, open an issue on the [auth0-cli repository](https://github.com/auth0/auth0-cli/issues).

## Next

- [Status](index.md#status): which parts of the registry and release path are in place.
- [Architecture](architecture.md) shows how the parts fit together and which files the CLI writes.
- [Reference](reference.md) lists the environment variables, reason codes and paths.
- [Agent mode and automation](automation.md) covers approval pins and non-interactive runs.
