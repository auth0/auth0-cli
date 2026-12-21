package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/auth0/auth0-cli/internal/display"
	"github.com/auth0/auth0-cli/internal/plugins"
	"github.com/auth0/auth0-cli/internal/plugins/devpolicy"
	"github.com/auth0/auth0-cli/internal/plugins/registry"
)

// refreshScopeTableCommand is what to run to download the registry index that the
// scope table comes from.
const refreshScopeTableCommand = "auth0 plugin search"

func pluginDevPolicyCmd(cli *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "policy",
		Short: "Create the dev policy of a plugin you are building",
		Long:  "Commands for the dev policy of a plugin you are building: the " + devpolicy.FileName + " that lists the Management API calls a linked build may make.",
		Example: `  auth0 plugin dev policy generate
  auth0 plugin dev policy generate ./checkmate --force`,
	}

	cmd.SetUsageTemplate(resourceUsageTemplate())
	cmd.AddCommand(generatePolicyCmd(cli))

	return cmd
}

func generatePolicyCmd(cli *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "generate [path]",
		Args:  cobra.MaximumNArgs(1),
		Short: "Write the dev policy of a plugin from its scopes",
		Long: "Write a " + devpolicy.FileName + " next to the plugin.json at the path, with a rule for every Management API call that the scopes the plugin declares allow. " +
			"The path is a directory that holds plugin.json, or the file itself, and defaults to the current directory.\n\n" +
			"The rules come from the scope table of the registry index that this CLI has downloaded, so the command works offline but needs that copy. " +
			"A scope allows a call when the table lists it for the call, either as a scope of the call or as a field scope that shows more of its answer, and a field scope allows only the calls that list it. " +
			"The rules name only the scopes the plugin declares, so a scope you add later allows nothing until you generate the file again. " +
			"A declared scope that allows no call in the table is a warning.\n\n" +
			"The file is written with the same content for the same input, readable only by you. " +
			"The command does not replace an existing " + devpolicy.FileName + " unless you give `--force`, and the person who approves the plugin is asked again when the file changes.\n\n" +
			"The manifest must pass the checks of `auth0 plugin dev validate`.",
		Example: `  auth0 plugin dev policy generate
  auth0 plugin dev policy generate ./checkmate
  auth0 plugin dev policy generate ./checkmate --force --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requirePluginDevMode(); err != nil {
				return err
			}

			path := "."
			if len(args) == 1 {
				path = args[0]
			}

			manifest, problems, err := checkPluginManifest(cmd.Root(), path)
			if err != nil {
				return validationError{err: err, reason: "plugin_manifest_invalid"}
			}

			if len(problems) > 0 {
				for _, problem := range problems {
					cli.renderer.Warnf("%s: %s", plugins.SafeText(problem.Path), plugins.SafeText(problem.Message))
				}

				return validationError{
					err:     fmt.Errorf("%s has %s", problemSubject(problems), pluralize(len(problems), "problem", "problems")),
					reason:  "plugin_manifest_invalid",
					details: problemDetails(problems),
				}
			}

			table, err := cachedScopeTableOrError(cmd, cli)
			if err != nil {
				return err
			}

			declared := scopeNames(manifest.Permissions().Scopes)

			file := devpolicy.File{Rules: policyRules(table, declared)}
			if len(file.Rules) == 0 {
				return validationError{
					err:    fmt.Errorf("none of the scopes the plugin declares (%s) allows a call in the scope table, so there is nothing to write. Declare the scopes of the calls the plugin makes", plugins.SafeText(strings.Join(declared, ", "))),
					reason: "plugin_policy_empty",
				}
			}

			// The rules go through the checks that a link and a run make, so that the
			// file is never one that they would refuse.
			if _, err := file.Index(); err != nil {
				return validationError{err: err, reason: "plugin_policy_invalid"}
			}

			data, err := encodePolicy(file)
			if err != nil {
				return err
			}

			target := devpolicy.PathFor(manifestDir(path), "")
			if abs, err := filepath.Abs(target); err == nil {
				target = abs
			}

			if err := writePolicyFile(target, data, cli.force); err != nil {
				return err
			}

			warnings := noRouteWarnings(declared, table)
			for _, warning := range warnings {
				cli.renderer.Warnf("%s", warning)
			}

			cli.renderer.Infof("Wrote %s with %s. Check it, then link the plugin with: auth0 plugin dev link %s",
				plugins.SafeText(target), pluralize(len(file.Rules), "rule", "rules"), plugins.SafeText(filepath.Dir(target)))
			cli.renderer.PluginPolicyGenerated(display.PluginPolicyGenerated{Path: target, Rules: len(file.Rules), Warnings: warnings})

			return nil
		},
	}

	cmd.Flags().BoolVar(&cli.force, "force", false, "Replace the "+devpolicy.FileName+" if there is one.")
	cmd.Flags().BoolVar(&cli.json, "json", false, "Output in json format.")
	cmd.Flags().BoolVar(&cli.jsonCompact, "json-compact", false, "Output in compact json format.")
	cmd.MarkFlagsMutuallyExclusive("json", "json-compact")

	return cmd
}

// cachedScopeTable returns the scope table of the registry index that was
// downloaded before, without going to the network. It reports false when there is
// no usable copy: no cache, a cache that cannot be verified or has expired, or an
// index that lists no scope table. The error says why, for a command that needs it.
func cachedScopeTable(cmd *cobra.Command, cli *cli) (*registry.ScopeTable, error) {
	svc, err := cli.getPlugins()
	if err != nil {
		return nil, err
	}

	index, _, err := svc.client.Load(cmd.Context())
	if err != nil {
		return nil, err
	}

	if index == nil || len(index.ScopeTable.Rules) == 0 {
		return nil, errors.New("the registry index lists no scope table")
	}

	table := index.ScopeTable

	return &table, nil
}

// cachedScopeTableOrError is cachedScopeTable for a command that cannot go on
// without it: the error says what to run to get the registry index.
func cachedScopeTableOrError(cmd *cobra.Command, cli *cli) (*registry.ScopeTable, error) {
	table, err := cachedScopeTable(cmd, cli)
	if err != nil {
		return nil, validationError{
			err:    fmt.Errorf("the scope table of the registry is not available offline: %s. Download the registry index with: %s", strings.TrimSuffix(plugins.SafeText(err.Error()), "."), refreshScopeTableCommand),
			reason: "plugin_scope_table_unavailable",
		}
	}

	return table, nil
}

// policyRules returns the rules of a dev policy for the scopes that a plugin
// declares: one for each rule of the scope table that a declared scope allows, in
// the order of the path and then the method. A declared scope allows a rule when
// the table lists it for that rule, as a scope of the call or as a field scope.
// The rules name the declared scopes only, so they allow nothing that the
// declared scopes would not allow against the table itself. A rule that only a
// field scope allows names that scope in anyOf, because a rule needs one.
func policyRules(table *registry.ScopeTable, declared []string) []registry.ScopeRule {
	var rules []registry.ScopeRule

	for _, source := range table.Rules {
		anyOf := declaredIn(source.AnyOf, declared)
		fields := declaredIn(source.FieldScopes, declared)

		if len(anyOf) == 0 && len(fields) == 0 {
			continue
		}

		rule := registry.ScopeRule{Method: source.Method, Path: source.Path, AnyOf: anyOf, FieldScopes: fields}
		if len(anyOf) == 0 {
			rule.AnyOf, rule.FieldScopes = fields, nil
		}

		rules = append(rules, rule)
	}

	slices.SortFunc(rules, func(a, b registry.ScopeRule) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}

		return strings.Compare(a.Method, b.Method)
	})

	return rules
}

// declaredIn returns the scopes of the list that are declared, sorted. It is nil
// when there are none.
func declaredIn(scopes, declared []string) []string {
	var found []string

	for _, scope := range scopes {
		if slices.Contains(declared, scope) {
			found = append(found, scope)
		}
	}

	slices.Sort(found)

	return slices.Compact(found)
}

// noRouteWarnings returns a warning for each declared scope that the table lists
// for no call, neither as a scope of the call nor as a field scope, in the order of
// the names.
func noRouteWarnings(declared []string, table *registry.ScopeTable) []string {
	warnings := []string{}

	for _, scope := range declared {
		listed := slices.ContainsFunc(table.Rules, func(rule registry.ScopeRule) bool {
			return slices.Contains(rule.AnyOf, scope) || slices.Contains(rule.FieldScopes, scope)
		})
		if !listed {
			warnings = append(warnings, fmt.Sprintf("scope %s allows no route in the scope table or the dev policy", plugins.SafeText(scope)))
		}
	}

	return warnings
}

// encodePolicy returns the document of a dev policy: two-space indentation, no
// escaping of <, > and &, and a line break at the end.
func encodePolicy(file devpolicy.File) ([]byte, error) {
	var out bytes.Buffer

	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")

	if err := encoder.Encode(file); err != nil {
		return nil, fmt.Errorf("failed to write the dev policy: %w", err)
	}

	return out.Bytes(), nil
}

// writePolicyFile writes the dev policy at the path, readable by its owner only.
// Without force it fails when the path is taken, and it never follows a link at
// the path: with force the file is replaced by a new one, so a link is replaced
// and what it points at is not written.
func writePolicyFile(path string, data []byte, force bool) error {
	taken := validationError{
		err:    fmt.Errorf("%s already exists. Use --force to replace it", plugins.SafeText(path)),
		reason: "plugin_policy_exists",
	}

	if !force {
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			return taken
		}

		if err != nil {
			return fmt.Errorf("failed to write the dev policy: %w", err)
		}

		_, err = file.Write(data)
		if err == nil {
			err = file.Chmod(0o600)
		}

		if closeErr := file.Close(); err == nil {
			err = closeErr
		}

		if err != nil {
			_ = os.Remove(path)

			return fmt.Errorf("failed to write the dev policy: %w", err)
		}

		return nil
	}

	staged, err := plugins.StageTempFile(filepath.Dir(path), devpolicy.FileName, data)
	if err != nil {
		return fmt.Errorf("failed to write the dev policy: %w", err)
	}

	if err := plugins.Rename(staged, path); err != nil {
		_ = os.Remove(staged)

		return fmt.Errorf("failed to write the dev policy: %w", err)
	}

	return nil
}
