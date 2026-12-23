---
layout: default
title: Troubleshooting
parent: Plugins
nav_order: 8
---

This page lists the errors you can get from the plugin commands, what each one means, and what to do about it. Find the message you see, or the `reason` from the JSON error, and follow the fix.

## Read an error

In a terminal, the CLI prints the message under a heading. With `--json`, `--json-compact` or in agent mode, the error is one JSON object on stderr. The `reason` is the stable part, and the message can change between releases:

```json
{"error":{"code":"validation","reason":"plugin_registry_unavailable","message":"..."}}
```

A plugin that fails by itself passes its own exit code on: when it exits with a code from 1 to 255, `auth0` exits with the same code. Every other failure exits with `1`, and an interrupt exits with `130`. See [Agent mode and automation](automation.md#exit-codes) for the error object and its `details`.

Some errors have no reason. They show `"code":"unknown"` and `"reason":"unclassified"`, and the message names the cause. Those errors are listed under [Install and update](#install-and-update) and [Other messages](#other-messages).

Each one names the file, plugin, version or tenant involved, and the next command to run.

## Running a plugin

When you run `auth0 <plugin>`, the CLI checks things in a fixed order and stops at the first failure. The order is described in [Getting started](getting-started.md). This table follows it.

| Reason | What it means | What to do |
| --- | --- | --- |
| No reason. The message names `AUTH0_CLI_PLUGINS_DISABLED`. | Plugins are turned off on this machine. | Unset the variable, or set it to `false`. Any value other than `true` or `false` also turns plugins off. |
| `plugin_verification_failed` | A file of the installed plugin no longer matches what was checked at install time, so the plugin does not run. | Reinstall it with `auth0 plugin install <name>`. |
| `plugin_registry_unavailable` | The CLI tried to refresh the registry index, and it could not use the saved copy either. The saved copy is missing, expired, no longer verifies, or older than the 7 days an installed plugin may run on a saved copy, or the number of days that the signed index sets, and the registry could not be reached or did not serve an index that can be trusted. A build linked in dev mode does not use the registry index, so it does not give this error. | Reconnect, then run `auth0 plugin search` to refresh the index. |
| `plugin_registry_no_root` | This build of the CLI has no root of trust for the registry, so it cannot verify any index. The message is `this build of the auth0 CLI cannot use the plugin registry yet. Update the auth0 CLI to a release that supports plugins: no trusted registry keys are embedded in this build`. | Update the CLI to a release that supports plugins. Reconnecting does not help. |
| `plugin_engines_unmet` | The installed version needs another version of the CLI than the one you run. The CLI checks this on every run, before anyone logs in. The message is `<name> <version> requires auth0-cli <range>. You have <version>. Use a version of the auth0 CLI in that range, or look for another version of the plugin with: auth0 plugin update <name>`. A linked build is not checked. | Use a version of the CLI in that range, or run `auth0 plugin update <name>` to look for another version of the plugin. |
| `plugin_dev_policy_missing` | A linked plugin has no dev policy at the path its link uses. | See [A linked plugin and its dev policy](#a-linked-plugin-and-its-dev-policy). |
| `plugin_dev_policy_invalid` | The dev policy of a linked plugin cannot be used. | See [A linked plugin and its dev policy](#a-linked-plugin-and-its-dev-policy). |
| `plugin_revoked` | The registry revoked this version. | Run `auth0 plugin update <name>`. |
| `plugin_interactive` | The command needs a terminal, and you used agent mode, `--no-input`, or no terminal. | Run it in a terminal. |
| `plugin_output_unsupported` | You asked for `--json`, `--json-compact`, `--csv` or agent mode, and the command does not declare it. | Remove the flag. For agent mode, use `--agent-mode=false`. |
| `plugin_not_approved` | You have not approved the plugin for this tenant, or it asks for something different from what you approved. | Run the `auth0 plugin approve` command in the message. |
| `plugin_approvals_damaged` | `approvals.json` cannot be read. | Remove the file named in the message, then approve again. The CLI does not delete it on its own. |
| `plugin_approval_check` | The approval check failed for another reason. The message says why. | Read the message and fix the value it names. |
| `plugin_no_tenant` | The CLI does not know which tenant to use. | Pass `--tenant <tenant>`, or log in with `auth0 login`. |
| `plugin_secret_invalid` | The secret paths that the command asks to keep under `permissions.secrets` cannot be used, so the run did not start. The message names the plugin and the command and not the path. | Tell the plugin's owner. The owner runs `auth0 plugin dev validate` to find the path, see [Secret paths](reference.md#secret-paths). |
| `plugin_session_unavailable` | There is no usable session for the tenant. | Run `auth0 login`. |
| `plugin_tenant_mismatch` | The session is for a different tenant than the one the plugin is approved for. | Pass `--tenant` for the approved tenant, or approve the plugin for the tenant you are logged in to. |
| `plugin_timeout_invalid` | The timeout in the plugin's manifest is not a usable duration. | Tell the plugin's owner. `auth0 plugin info` shows who that is. |
| `plugin_command_missing` | The plugin has no command with that name any more. | Run it again. If it persists, reinstall the plugin. |
| `plugin_changed` | The plugin changed on disk while the CLI was opening the session. For a linked build this includes `dev-policy.json`. | Run the command again. |
| `plugin_ambiguous_subcommand` | A call of a command that runs and has subcommands, such as the root command, has a subcommand name among its arguments, before a bare `--`. For example, `auth0 checkmate --flag scan` is refused, because `scan` may be the value of `--flag`, and the root command must not run with the permissions of `scan`. The CLI cannot tell which command you meant. | Type the subcommand first, write the flag as `--flag=value`, or put the argument after `--`. See [Nested commands](building.md#nested-commands). |

### Not approved

```text
=== other.us.auth0.com error

 ▸    checkmate is not approved for other.us.auth0.com. Run: auth0 plugin approve auth0/checkmate --tenant other.us.auth0.com
```

Approval belongs to a tenant and to a set of permissions. A new version that asks for something different gives the same error with different text:

```text
 ▸    checkmate changed what it asks for since you approved it for acme.us.auth0.com. Run: auth0 plugin approve auth0/checkmate --tenant acme.us.auth0.com
```

For a linked build, the message also says that it needs a new approval when its permissions or its `dev-policy.json` change. See [A linked plugin and its dev policy](#a-linked-plugin-and-its-dev-policy).

### A plugin that does not verify

If the executable was changed after the install, the run stops:

```text
 ▸    checkmate no longer matches what was verified when it was installed (the hash of checkmate changed), so it will not run. Reinstall it with: auth0 plugin install checkmate
```

If `plugin.json` was changed, the plugin is not offered as a command, and running `auth0 checkmate` does not run it. When the saved registry index lists the plugin, the CLI says that it is available to install:

```text
 ▸    Plugin "checkmate" is available. Install it with: auth0 plugin install checkmate
```

If the saved index does not list it, the CLI reports the command as unknown. In both cases, `auth0 plugin info checkmate` shows `INSTALLED  1.0.0 (failed verification)` and says what changed. The fix is the install command from the message.

### The registry index is old or cannot be reached

Searching and running a plugin use the saved copy of the registry index when the registry cannot be reached. A run that finds the saved copy old, expired, missing or no longer verifying tries to refresh it first, and it is refused only when that refresh fails and there is no saved copy that it can use. The CLI tells you how old the copy is:

```text
 ▸    The registry could not be reached at <URL of the file>: <error> (using the cached index from 4 days ago)
```

The CLI uses the saved copy in the same way when the registry serves older metadata or an older index than the CLI has already accepted, and when another auth0 process is refreshing the registry. When the registry has stopped re-signing its metadata, so that the timestamp it serves has expired, the warning reads:

```text
 ▸    The registry has not been re-signed since 2026-10-01T00:00:00Z (using the cached index from 9 days ago)
```

In all of these cases the time of the last refresh does not change, so the saved copy keeps its age. A plugin keeps running on the saved copy for up to 7 days after the last good refresh, or the number of days that the signed index sets with `offlineGraceDays`. After that, a run tries to refresh the index first, and it stops with `plugin_registry_unavailable` only when that fails too:

```text
 ▸    checkmate 1.0.0 was not run, because the registry index cannot be trusted: The registry index was last refreshed 44 days ago, so installed plugins cannot run until it is refreshed. Reconnect and run: auth0 plugin search.
```

If the last refresh is more than 5 minutes in the future, the CLI shows this warning: `The registry index was refreshed at a time that has not come yet, so the clock may be wrong.` Check the clock of your machine.

If you are behind a proxy, set `HTTPS_PROXY`. If the registry address is blocked, point the `auth0` registry at a mirror, as described in [Managing plugins](managing.md).

## Install and update

Installing and updating need an index that was refreshed within the last day. When the refresh fails, the message looks like this, with the command you ran in place of the placeholder:

```text
 ▸    installing a plugin needs a current registry index, but the registry at <registry URL> could not be refreshed: <why>. Reconnect and run: auth0 plugin install <plugin>
```

These errors have a reason:

| Reason | What it means | What to do |
| --- | --- | --- |
| `plugin_registry_no_root` | This build of the CLI has no root of trust for the registry, so it cannot verify any index. The message is `this build of the auth0 CLI cannot use the plugin registry yet. Update the auth0 CLI to a release that supports plugins: no trusted registry keys are embedded in this build`. | Update the CLI to a release that supports plugins. Reconnecting does not help. |
| `plugin_reference` | The plugin name or version is not valid. | Names use lowercase letters, digits and hyphens, and start with a letter or digit. A version has the form `MAJOR.MINOR.PATCH`, with an optional prerelease such as `-beta.1`. Build metadata, uppercase letters and a leading `v` are refused. To install an exact version, use `auth0 plugin install name@version`. |
| `plugin_name_reserved` | The plugin has the name of a core command. | The plugin cannot be installed under that name. The message says `auth0 already has a command named "<name>". Plugin names cannot shadow core commands`. |
| `plugin_not_installed` | `update`, `uninstall` or `approve` named a plugin that is not installed. | Install it first, or check the spelling. The message lists the installed plugins, or says that none are installed. |
| `missing_required_args` | `plugin install`, `plugin info` or `plugin uninstall` was run without a plugin where no list can be shown: there is no terminal, `--no-input` is set, or the CLI is in agent mode. | Give the name or ID of the plugin. `auth0 plugin search` lists the plugins of the registry and `auth0 plugin list` the installed ones. |
| `plugin_update_target` | `plugin update` was run with no name and without `--all`. | Give one name, or use `--all`. |
| `plugin_no_tenant` | `approve` has no tenant to approve the plugin for. | Pass `--tenant <tenant>`, or log in with `auth0 login`. |
| `interactive_approval_required` | `approve` ran where nobody can answer: in agent mode, with `--no-input`, or without a terminal. The message is `only a person can approve a plugin. Run this in a terminal:` followed by the `auth0 plugin approve` command to run. Nothing was approved, and no consent screen was shown. | Run the command from the message in a terminal. |

Install works without a tenant. It installs the plugin and tells you to approve it later. An update that asks for new permissions and has no tenant to ask about keeps the installed version, and it says so.

Other errors from these commands have no reason, so the JSON shows `unclassified`. The message names the cause. The table below lists the messages you are most likely to see. The plugin name is the short name, such as `checkmate`, or the full ID, such as `auth0/checkmate`, depending on the message.

| Message starts with or contains | What it means | What to do |
| --- | --- | --- |
| `<name> is not listed in the auth0 registry.` | There is no such plugin in the registry. | Check the spelling with `auth0 plugin search`. |
| `<name> <version> is not available in the auth0 registry.` | The version does not exist. The message lists the versions that do. | Pick one of them. |
| `<name> <version> has no build for <machine>.` | The version has no build for your operating system and architecture. The message lists the platforms it supports. | Install one of those versions, or use another machine. |
| `<name> <version> requires auth0-cli <range>. You have <version>.` | The plugin needs another version of the CLI. | Update the CLI. |
| `<name> <version> targets plugin API version <n>, which needs a newer auth0 CLI.` | The plugin was built for a newer plugin API. | Update the CLI. |
| `<name> <version> was revoked: <reason>.` | The registry revoked this version. | Install a newer one with `auth0 plugin update <name>`. |
| `Downloaded file does not match the registry hash. The file was discarded.` | The download is not the file the signed registry lists. Nothing was installed. | Try again. If it repeats, do not install the plugin, and report it as described in [Security and trust model](security.md). |
| `Downloaded file does not have the size the registry lists.` or `The download is larger than allowed.` | The file is not the one the registry lists, for the same reason. | Try again. If it repeats, report it. |
| `The plugin could not be downloaded. The registry lists it, but the file is unavailable.` | The release file is missing, or the server refused it. | Try again later. If it persists, tell the plugin's owner. |
| `Plugins can only be downloaded over https from GitHub release hosts.` | The registry points at a host that plugins cannot come from. | Report it. This is a registry problem. |
| `the server stopped sending data`, with a time such as `for 1m0s` | The download got no data for 60 seconds, so the CLI stopped it. | Try again. If it persists, check your network, and any proxy between you and the registry. |
| `The plugin archive is not a valid plugin archive.` or `The artifact does not match the registry record.` | The file is not what the registry describes. Nothing was installed. | Report it to the plugin's owner. |
| `The auth0 registry index failed signature verification.` | The signed registry metadata does not have enough valid signatures from the keys the CLI trusts, or the index does not have the length and hash that the signed metadata gives. The same message appears when a saved root does not verify. The CLI never falls back to an unverified index, and it does not use the saved copy after this error. | Check for a proxy or mirror that changes the files. If there is none, report it. If the message names a saved file and a folder to remove, remove that folder to start over. |
| `The registry index expired` | The root, the snapshot or targets file, or the index itself is past its expiry date. The message names the file. An expired timestamp alone does not cause this error when a saved copy is usable, because the CLI shows the "has not been re-signed" warning instead. | Reconnect and refresh with `auth0 plugin search`. If it persists, the registry has not been re-signed, so report it. |
| `The registry index is older than one that was already accepted.` | The registry served an older index, or older metadata, than one the CLI already saw, or its files are out of step with each other. When a saved copy is usable, the CLI uses it and shows this as a warning. | Try again later. If it persists, report it. |
| `The registry index uses a newer format. Update the auth0 CLI to use it.` | The CLI is too old for the registry. | Update the CLI. |
| `Another auth0 process is changing the installed plugins. Try again in a moment.` | Two CLI processes tried to change the plugins at once. | Run the command again. |
| `Another auth0 process is refreshing the registry. Try again in a moment.` | Two CLI processes tried to refresh the registry index at once. | Run the command again. |
| `Another auth0 process changed this plugin while the change was being approved. Run the command again.` | The plugin changed after you answered the consent screen. Nothing was changed. | Run the command again. |

### Other messages

Some messages come from the approvals and the lockfile. They have no reason, so the JSON shows `unclassified`:

| Message starts with or contains | What it means | What to do |
| --- | --- | --- |
| `The plugin approvals file is damaged.` | `approvals.json` cannot be read, so the CLI does not treat it as empty. The message names the file. | Remove the file that the message names, then approve the plugin again. |
| `The plugin lockfile is damaged.` | `plugins.lock.json` cannot be read. The CLI never replaces it on its own. | Remove the `plugins` folder described in [Managing plugins](managing.md), then install again. |
| `this is a destructive command; re-run with --force` | `uninstall` ran in agent mode without `--force`. | Add `--force`, or run the command in a terminal. |

An invalid `AUTH0_CLI_PLUGIN_APPROVALS` value is also an error. Its reason is `local_validation`. The message is `The value of AUTH0_CLI_PLUGIN_APPROVALS is not valid.` followed by the entry that is wrong, and the form it must have. Each entry is `registry/name@sha256:<hash>`, separated by commas. See [Agent mode and automation](automation.md).

If the pin is valid, but the run still says the plugin is not approved, the plugin asks for different permissions than the ones you pinned. Read the current hash with `auth0 plugin info <name>`, and compare it with the pin.

### Files that look damaged after sudo

If you run the CLI with `sudo` while `HOME` still points at your own home folder, the CLI runs as root. It then refuses `approvals.json` and `dev-links.json`, because you own them and not root, so they look damaged. Run the CLI as yourself, without `sudo`. The files are fine, so do not remove them. `auth0 logout` still works under `sudo`, because it never trusts a file it cannot read: it removes the approvals file, and the plugins ask for approval again on the next run.

## The plugin ran and failed

When the plugin starts and then fails, the error has the code `plugin`. The reason says how it ended:

| Reason | What it means | What to do |
| --- | --- | --- |
| `plugin_exit` | The plugin exited with a code other than zero. The CLI exits with the same code. The message shows the code, and agents get it as `details.exitCode`. A code that is above 255 or negative is mapped into 1 to 255. | Read what the plugin printed. The plugin's owner explains its exit codes. |
| `plugin_timeout` | The plugin ran longer than its timeout, and the CLI stopped it along with its child processes. | Run it again. If the task is long, ask the plugin's owner about the timeout. |
| `plugin_interrupted` | You interrupted the run, for example with Ctrl-C, and the CLI exits with `130`. A second Ctrl-C does not wait for the plugin to stop. It kills the plugin and everything it started. | None. |
| `plugin_start_failed` | The CLI could not start the plugin. The message has the cause. | Reinstall the plugin. If it persists, report it with the full message. |

If the CLI printed that the proxy denied API calls, the plugin asked for something that its manifest does not declare:

```text
 ▸    Plugin auth0/checkmate: 2 API calls were denied:
        read:users for GET /api/v2/users
        GET /oauth/token
      Review permissions.scopes in plugin.json.
```

The plugin may still have finished. The line is written for the plugin's author, so pass it to the owner listed as `OWNER` in `auth0 plugin info`. In agent mode the line is not printed, and a failed run lists the same calls in `details.deniedCalls`. With `--json` the line is still printed, and `details.deniedCalls` has the same calls.

The summary can also say that Auth0 refused calls because your session lacks a scope, with a line such as `Auth0 also refused 2 calls because your session lacks a scope.` In that case, run the `auth0 login` command that the install warning gave you, with the scopes it lists.

### Calls that Auth0 refused

A call can also fail because Auth0 answered it with an error, and a scope does not fix that. The summary then has a second part with one line for each call, and the failed run lists the call with `kind` `refused` in `details.deniedCalls`:

```text
 ▸    Plugin auth0/checkmate: 1 API call was refused by Auth0, not a scope problem:
        GET /api/v2/hooks: 403 hooks_not_allowed, "Hooks are not allowed for this tenant, please use Actions instead."
```

The proxy tells two kinds of 403 apart. A 403 with the error code `insufficient_scope` is about scopes. Either the proxy denied the call because the command did not declare the scope, or Auth0 refused it because your login does not have the scope. Any other 403 reaches the plugin as it is and is listed in the summary as refused by Auth0, with the message of Auth0 that says what is wrong. Any other 4xx answer of Auth0, such as a 404 for something the tenant does not have or a 429 for too many requests, also reaches the plugin as it is, but it is a normal answer that the plugin handles and is not listed. Wait and run again for a 429. For a refusal, the plugin's owner can help. A 401 does not reach the plugin, because the proxy renews the token and sends the call again, see [A session that ends during a run](#a-session-that-ends-during-a-run).

The summary can also have a third part for calls that the proxy rejected for another reason, such as a `Host` header that is not the proxy's own, a path that is not in its canonical form, a method that is not allowed, an ambiguous path or a forbidden path. It reads `N API calls were rejected by the proxy, not a scope problem:`, and the failed run lists these calls with the `kind` `rejected`. Declaring a scope does not fix them.

### A session that ends during a run

A user login cannot be renewed while the plugin runs. When the session ends in the middle of a run, the plugin gets `session_expired`. The same happens when you log out of the tenant during the run. Run `auth0 login` and start the command again. The CLI also warns before a run when the session ends before the command's timeout. In agent mode that warning is added to the error of a run that fails. See [Session limits](contract.md#session-limits) for what a plugin should do.

## Author commands

These reasons come from the commands under `auth0 plugin dev`. All of them need `AUTH0_CLI_PLUGIN_DEV_MODE=true`. See [Building a plugin](building.md) and [Reference](reference.md).

| Reason | What it means |
| --- | --- |
| `plugin_dev_mode_required` | The author commands are off. Set `AUTH0_CLI_PLUGIN_DEV_MODE=true`. |
| `plugin_create_invalid` | `plugin dev create` was given a value it cannot use. The message names it. |
| `plugin_link_invalid` | A link cannot be made, or the linked build cannot be used. The message says why, and names the `validate` and `unlink` commands. A dev policy that cannot be used, or a `--policy` file that is missing, gives this reason when you link. |
| `plugin_not_linked` | `plugin dev unlink` named a plugin that is not linked. The message lists the linked plugins, or says that none are linked. |
| `plugin_manifest_invalid` | `plugin dev validate`, `plugin dev record` or `plugin dev policy generate` found problems in `plugin.json` or in `dev-policy.json`. The `details` object has a `problems` list, and each entry has the `path` of the field or file and a `message`. With `--json`, `validate` also prints the same list on stdout, next to `valid`. |
| `plugin_scope_table_unavailable` | `plugin dev policy generate` has no copy of the scope table of the registry. It makes no network call, so refresh the index first with `auth0 plugin search`. A build that has no trusted registry root cannot do that, so write the file by hand. |
| `plugin_policy_exists` | `plugin dev policy generate` found a `dev-policy.json` and did not replace it. Pass `--force` to replace it. |
| `plugin_policy_empty` | None of the scopes that the plugin declares allows a call in the scope table, so there is nothing to write. Declare the scopes of the calls the plugin makes. |
| `plugin_policy_invalid` | The rules that `plugin dev policy generate` built did not pass the checks that a link and a run make, so nothing was written. |

### A linked plugin and its dev policy

A linked build does not use the registry. It runs against the `dev-policy.json` next to its `plugin.json`, or against the file you gave with `auth0 plugin dev link --policy`. See [The dev policy](building.md#the-dev-policy).

**`plugin_dev_policy_missing`.** The plugin did not start, because there is no dev policy at the path its link uses. A linked plugin has no default policy, so it does not run without one:

```text
===  example.us.auth0.com error

 ▸    Checkmate 0.1.0 was not run, because its dev policy cannot be used: there is no dev policy at /home/you/checkmate/dev-policy.json. Create a dev-policy.json next to plugin.json, or give the file with: auth0 plugin dev link --policy <file>
```

Create the file, or link again with `--policy <file>`. `auth0 plugin dev create` writes a starter file for a new project, and `auth0 plugin dev policy generate` writes one from the scope table of the registry, see [Generate the dev policy](building.md#generate-the-dev-policy).

**`plugin_dev_policy_invalid`.** The file exists, but the CLI refuses it. The message names the file and the cause. The file is read strictly, so check for these:

- An unknown key, a repeated key, or a field name with the wrong case. The names of a rule are `method`, `path`, `anyOf` and `fieldScopes`, and the names of the file are `rules` and `secretFields`.
- An empty or `null` `secretFields`. Leave the key out instead. When `secretFields` is an object, the only keys are `anywhere` and `paths`, and a path must follow the grammar in [Secret fields by path](building.md#secret-fields-by-path).
- More than one JSON document in the file, or a file over 1 MiB, or a file that is not a regular file.
- No rule at all. The file needs at least one rule.
- A rule or a secret field name that the registry would refuse.

Run `auth0 plugin dev validate` in the plugin directory to see the problems, then fix the file. The command checks the `dev-policy.json` next to `plugin.json`, not a file that you gave with `--policy`. You do not need to link again, because the CLI reads the file on every run. If you changed it, approve the plugin again, see below.

**Not approved after you edited the policy.** The approval of a linked build covers the exact bytes of `dev-policy.json`. After any edit, even a change of spacing, the next run stops. If the edit left the file unusable, the reason is `plugin_dev_policy_invalid`, see above. After a valid edit, the reason is `plugin_not_approved` and the message says that a linked plugin needs a new approval when its permissions or its `dev-policy.json` change. Run the `auth0 plugin approve` command from the message and check the rules it prints. If the plugin edits the file itself, it needs a new approval after every such edit, and you should look at why it does that. If the file changes while the plugin is starting, the run stops with `plugin_changed`. Run it again.

**A denied call.** When a linked plugin makes a call that the dev policy does not allow, the summary after the run says what to change:

```text
 ▸    Plugin auth0/checkmate: 1 API call was denied:
        GET /api/v2/stats/daily
      Review permissions.scopes in plugin.json.
      Add to /home/you/checkmate/dev-policy.json: { "method": "GET", "path": "/api/v2/stats/daily", "anyOf": ["<scope>"] } (use {id} where the path has an id)
```

- `Add to <file>: { ... }` means no rule matched the call. Add that rule to the file, with the scope that should allow it in place of `<scope>`, and use `{id}` for the parts of the path that change. The scope must also be declared in `plugin.json`. Then approve the plugin again.
- `Declare "<scope>" under permissions.scopes in plugin.json.` means a rule matched, but the command did not declare the scope that allows the call. Add the scope to `permissions.scopes`, and approve again.
- `Add a rule to <file> for <method> <path>. Use {id} for the parts that change.` means the path has characters that a rule cannot hold as they are, so the CLI does not print a ready-made rule. Write the rule by hand.

The proxy answers the plugin with `no_scope_rule` for the first case and `insufficient_scope` for the second. See [Reference](reference.md#proxy-error-codes).

## Start over

If the plugin state looks wrong and nothing above fits, `auth0 plugin uninstall <name>` removes one plugin with its versions and approvals. To clear everything, remove the `plugins` folder described in [Managing plugins](managing.md). The next install downloads the registry index again and asks for approval again. Nothing else in the CLI's configuration lives in that folder.

## Report a problem

If you think a plugin or the registry is unsafe, or a check failed in a way you cannot explain, follow the reporting steps in [Security and trust model](security.md). For a bug in the plugin commands, open an issue on the CLI repository. Include the full message, the reason code, the plugin and its version, and the version of the CLI. Remove any tokens and client secrets before you paste output.

## Next

- [Reference](reference.md): reason codes, environment variables and paths in one place.
- [Agent mode and automation](automation.md): the error object and exit codes.
- [Managing plugins](managing.md): where the files are and how to remove them.
