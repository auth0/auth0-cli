package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/AlecAivazis/survey/v2"
	"github.com/auth0/go-auth0"
	"github.com/auth0/go-auth0/management"
	"github.com/pmezard/go-difflib/difflib"
	"github.com/spf13/cobra"

	"github.com/auth0/auth0-cli/internal/ansi"
	"github.com/auth0/auth0-cli/internal/prompt"
)

var (
	actionID = Argument{
		Name: "Id",
		Help: "Id of the action.",
	}

	actionName = Flag{
		Name:       "Name",
		LongForm:   "name",
		ShortForm:  "n",
		Help:       "Name of the action.",
		IsRequired: true,
	}

	actionTrigger = Flag{
		Name:       "Trigger",
		LongForm:   "trigger",
		ShortForm:  "t",
		Help:       "Trigger of the action. At this time, an action can only target a single trigger at a time.",
		IsRequired: true,
	}

	actionCode = Flag{
		Name:         "Code",
		LongForm:     "code",
		ShortForm:    "c",
		Help:         "Code content for the action.",
		AlwaysPrompt: true,
	}

	actionDependency = Flag{
		Name:      "Dependency",
		LongForm:  "dependency",
		ShortForm: "d",
		Help:      "Third party npm module, and its version, that the action depends on.",
	}

	actionSecret = Flag{
		Name:      "Secret",
		LongForm:  "secret",
		ShortForm: "s",
		Help:      "Secrets to be used in the action.",
	}

	actionRuntime = Flag{
		Name:      "Runtime",
		LongForm:  "runtime",
		ShortForm: "r",
		Help:      "Runtime to be used in the action.  Possible values are: node26, node22(recommended), node18, node16, node12",
	}

	actionModule = Flag{
		Name:      "Module",
		LongForm:  "module",
		ShortForm: "m",
		Help:      "Action module to associate with the action, as comma-separated key=value pairs matching the API fields: module_id and module_version_id (both required, UUIDs). Can be passed multiple times to associate several modules.",
	}

	actionTemplates = map[string]string{
		"post-login":             actionTemplatePostLogin,
		"credentials-exchange":   actionTemplateCredentialsExchange,
		"pre-user-registration":  actionTemplatePreUserRegistration,
		"post-user-registration": actionTemplatePostUserRegistration,
		"post-change-password":   actionTemplatePostChangePassword,
		"send-phone-message":     actionTemplateSendPhoneMessage,
		"custom-email-provider":  actionTemplateCustomEmailProvider,
		"custom-phone-provider":  actionTemplateCustomPhoneProvider,
		"event-stream":           actionTemplateEventStream,
	}
)

func actionsCmd(cli *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "actions",
		Short: "Manage resources for actions",
		Long: `Actions are secure, tenant-specific, versioned functions written in Node.js that execute
at certain points within the Auth0 platform. Actions are used to customize and extend Auth0's
capabilities with custom logic.

## Schema Discovery & JSON Input

Use '--schema' on a command to print its request payload schema, and '--data'
to provide that payload programmatically (validated against the schema before the call).

Examples:
  auth0 actions create --schema                    # Show the create payload schema
  auth0 actions create --data @action.json         # Create from JSON file
  auth0 actions create --data '{"name":"..."}'     # Create from inline JSON

For more details: https://auth0.com/docs/api/management/v2`,
	}

	cmd.SetUsageTemplate(resourceUsageTemplate())
	cmd.AddCommand(listActionsCmd(cli))
	cmd.AddCommand(createActionCmd(cli))
	cmd.AddCommand(showActionCmd(cli))
	cmd.AddCommand(updateActionCmd(cli))
	cmd.AddCommand(deleteActionCmd(cli))
	cmd.AddCommand(deployActionCmd(cli))
	cmd.AddCommand(openActionCmd(cli))
	cmd.AddCommand(diffActionCmd(cli))
	cmd.AddCommand(actionsModulesCmd(cli))

	return cmd
}

func listActionsCmd(cli *cli) *cobra.Command {
	var inputs struct {
		Schema bool
		Query  string
	}

	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Args:    cobra.NoArgs,
		Short:   "List your actions",
		Long: `List your existing actions. To create one, run: ` + "`auth0 actions create`" + `.

Use '--schema' to see available query parameters.
Use '--query' to filter results via a JSON object (any API-supported parameter works immediately).`,
		Example: `  auth0 actions list
  auth0 actions ls
  auth0 actions ls --json
  auth0 actions ls --json-compact
  auth0 actions ls --csv

  # Discover the query schema
  auth0 actions list --schema
  auth0 actions list --schema --json

  # JSON query (for agents and automation)
  auth0 actions list --query '{"triggerId":"post-login"}'
  auth0 actions list --query '{"deployed":"true"}' --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if inputs.Schema {
				return printOperationSchema(cli, "GET", "/actions/actions")
			}

			if inputs.Query != "" {
				return runJSONQuery(cli, cmd, jsonQuerySpec{
					Path:      "actions/actions",
					SchemaCmd: "auth0 actions list",
				}, inputs.Query)
			}

			var list []*management.Action

			if err := ansi.Waiting(func() (err error) {
				list, err = cli.listActions(cmd.Context())
				return err
			}); err != nil {
				return fmt.Errorf("failed to list actions: %w", err)
			}

			cli.renderer.ActionList(list)

			return nil
		},
	}

	cmd.Flags().BoolVar(&cli.json, "json", false, "Output in json format.")
	cmd.Flags().BoolVar(&cli.jsonCompact, "json-compact", false, "Output in compact json format.")
	cmd.Flags().BoolVar(&cli.csv, "csv", false, "Output in csv format.")
	cmd.MarkFlagsMutuallyExclusive("json", "json-compact", "csv")
	schemaFlag.RegisterBool(cmd, &inputs.Schema, false)
	listQueryFlag.RegisterString(cmd, &inputs.Query, "")

	return cmd
}

func showActionCmd(cli *cli) *cobra.Command {
	var inputs struct {
		ID string
	}

	cmd := &cobra.Command{
		Use:   "show",
		Args:  cobra.MaximumNArgs(1),
		Short: "Show an action",
		Long:  "Display the name, type, status, code and other information about an action.",
		Example: `  auth0 actions show
  auth0 actions show <action-id>
  auth0 actions show <action-id> --json
  auth0 actions show <action-id> --json-compact`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				if err := actionID.Pick(cmd, &inputs.ID, cli.actionPickerOptions); err != nil {
					return err
				}
			} else {
				inputs.ID = args[0]
			}

			var action *management.Action

			if err := ansi.Waiting(func() (err error) {
				action, err = cli.api.Action.Read(cmd.Context(), inputs.ID)
				return err
			}); err != nil {
				return fmt.Errorf("failed to read action with ID %q: %w", inputs.ID, err)
			}

			cli.renderer.ActionShow(action)

			return nil
		},
	}

	cmd.Flags().BoolVar(&cli.json, "json", false, "Output in json format.")
	cmd.Flags().BoolVar(&cli.jsonCompact, "json-compact", false, "Output in compact json format.")

	return cmd
}

func createActionCmd(cli *cli) *cobra.Command {
	var inputs struct {
		Name         string
		Trigger      string
		Code         string
		Dependencies map[string]string
		Secrets      map[string]string
		Runtime      string
		Modules      []string
		Data         string
		Schema       bool
	}

	cmd := &cobra.Command{
		Use:   "create",
		Args:  cobra.NoArgs,
		Short: "Create a new action",
		Long: `Create a new action.

To create interactively, use 'auth0 actions create' with no flags.

To create non-interactively, supply the action name, trigger, code, secrets and dependencies through the flags.

## JSON Input (for agents and automation)

Use '--schema' to print the request payload schema, then '--data' to provide
action data as JSON:
  - Inline JSON: --data '{"name":"my-action",...}'
  - From file: --data @action.json
  - From stdin: pipe data in (e.g. cat action.json | auth0 actions create)

The JSON is validated against the OpenAPI schema before sending to the API.`,
		Example: `  # Interactive mode
  auth0 actions create

  # Flag-based mode
  auth0 actions create --name myaction --trigger post-login
  auth0 actions create --name myaction --trigger post-login --code "$(cat path/to/code.js)" --module "module_id=mod_123,module_version_id=ver_456"
  auth0 actions create -n myaction -t post-login -c "$(cat path/to/code.js)" -r node18 --json
  auth0 actions create -n myaction -t post-login -c "$(cat path/to/code.js)" -d "lodash=4.0.0" -s "API_KEY=value" --json-compact

  # JSON input mode (for agents and automation)

  # Discover the payload schema
  auth0 actions create --schema
  auth0 actions create --schema --json

  # JSON input mode (for agents and automation)
  auth0 actions create --data '{"name":"my-action","supported_triggers":[{"id":"post-login","version":"v3"}]}'
  auth0 actions create --data @action.json
  cat action.json | auth0 actions create
  auth0 actions create --data @action.json --json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Schema discovery mode: print the request payload and exit.
			if inputs.Schema {
				return printOperationSchema(cli, "POST", "/actions/actions")
			}

			// JSON input mode (for agents and automation): explicit --data or piped stdin.
			payload, provided, err := ResolveData(cmd)
			if err != nil {
				return err
			}
			if provided {
				return createActionFromJSON(cli, cmd, payload)
			}

			if err := actionName.Ask(cmd, &inputs.Name, nil); err != nil {
				return err
			}

			triggers, err := getCurrentTriggers(cmd.Context(), cli)
			if err != nil {
				return fmt.Errorf("failed to retrieve available triggers: %w", err)
			}

			triggerIDs := make([]string, 0)
			for _, t := range triggers {
				triggerIDs = append(triggerIDs, t.GetID())
			}

			if err := actionTrigger.Select(cmd, &inputs.Trigger, triggerIDs, nil); err != nil {
				return err
			}

			if err := actionCode.OpenEditor(
				cmd,
				&inputs.Code,
				actionTemplate(inputs.Trigger),
				inputs.Name+".*.js",
				cli.actionEditorHint,
			); err != nil {
				return err
			}

			var version string
			for _, t := range triggers {
				if t.GetID() == inputs.Trigger {
					version = t.GetVersion()
					break
				}
			}

			action := &management.Action{
				Name: &inputs.Name,
				SupportedTriggers: []management.ActionTrigger{
					{
						ID:      &inputs.Trigger,
						Version: &version,
					},
				},
				Runtime:      &inputs.Runtime,
				Code:         &inputs.Code,
				Dependencies: inputDependenciesToActionDependencies(inputs.Dependencies),
				Secrets:      inputSecretsToActionSecrets(inputs.Secrets),
			}

			if len(inputs.Modules) != 0 {
				modules, err := inputModulesToActionModules(inputs.Modules)
				if err != nil {
					return err
				}
				action.Modules = modules
			}

			if err := ansi.Waiting(func() error {
				return cli.api.Action.Create(cmd.Context(), action)
			}); err != nil {
				return fmt.Errorf("failed to create action: %w", err)
			}

			cli.renderer.ActionCreate(action)

			return nil
		},
	}

	cmd.Flags().BoolVar(&cli.json, "json", false, "Output in json format.")
	cmd.Flags().BoolVar(&cli.jsonCompact, "json-compact", false, "Output in compact json format.")
	actionName.RegisterString(cmd, &inputs.Name, "")
	actionTrigger.RegisterString(cmd, &inputs.Trigger, "")
	actionCode.RegisterString(cmd, &inputs.Code, "")
	actionDependency.RegisterStringMap(cmd, &inputs.Dependencies, nil)
	actionSecret.RegisterStringMap(cmd, &inputs.Secrets, nil)
	actionRuntime.RegisterString(cmd, &inputs.Runtime, "")
	actionModule.RegisterStringArray(cmd, &inputs.Modules, nil)
	dataFlag.RegisterString(cmd, &inputs.Data, "")
	schemaFlag.RegisterBool(cmd, &inputs.Schema, false)

	// --data supplies the whole payload, so it cannot be combined with the
	// granular input flags. Output flags (--json) and --schema are not affected.
	markDataExclusive(cmd)

	return cmd
}

func updateActionCmd(cli *cli) *cobra.Command {
	var inputs struct {
		ID           string
		Name         string
		Code         string
		Dependencies map[string]string
		Secrets      map[string]string
		Runtime      string
		Modules      []string
		Data         string
		Schema       bool
	}

	cmd := &cobra.Command{
		Use:   "update",
		Args:  cobra.MaximumNArgs(1),
		Short: "Update an action",
		Long: `Update an action.

To update interactively, use 'auth0 actions update' with no arguments.
To update non-interactively, supply the action id, name, code, secrets and dependencies through the flags.
## JSON Input (for agents and automation)

Use '--schema' to print the request payload schema, then '--data' to provide
update data as JSON:
  - Inline JSON: --data '{"name":"updated-name","runtime":"node22"}'
  - From file: --data @update.json
  - From stdin: pipe data in (e.g. cat update.json | auth0 actions update <id>)

The JSON is validated against the OpenAPI schema before sending to the API.`,
		Example: `  # Interactive mode
  auth0 actions update
  auth0 actions update <action-id>

  # Flag-based mode
  auth0 actions update <action-id> --runtime node18
  auth0 actions update <action-id> --name myaction --code "$(cat path/to/code.js)"
  auth0 actions update <action-id> --module "module_id=mod_123,module_version_id=ver_456" --json
  auth0 actions update <action-id> -n myaction -c "$(cat path/to/code.js)" -d "lodash=4.0.0" --json-compact

  # JSON input mode (for agents and automation)

  # Discover the payload schema
  auth0 actions update --schema
  auth0 actions update --schema --json

  # JSON input mode (for agents and automation)
  auth0 actions update <action-id> --data '{"name":"updated-name","runtime":"node22"}'
  auth0 actions update <action-id> --data @update.json
  cat update.json | auth0 actions update <action-id>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Schema discovery mode: print the request payload and exit.
			// This does not require an action ID.
			if inputs.Schema {
				return printOperationSchema(cli, "PATCH", "/actions/actions/{id}")
			}

			if len(args) > 0 {
				inputs.ID = args[0]
			} else {
				if err := actionID.Pick(cmd, &inputs.ID, cli.actionPickerOptions); err != nil {
					return err
				}
			}

			// JSON input mode (for agents and automation): explicit --data or piped stdin.
			payload, provided, err := ResolveData(cmd)
			if err != nil {
				return err
			}
			if provided {
				return updateActionFromJSON(cli, cmd, inputs.ID, payload)
			}

			var oldAction *management.Action
			err = ansi.Waiting(func() (err error) {
				oldAction, err = cli.api.Action.Read(cmd.Context(), inputs.ID)
				return err
			})
			if err != nil {
				return fmt.Errorf("failed to read action with ID %q: %w", inputs.ID, err)
			}

			if err := actionName.AskU(cmd, &inputs.Name, oldAction.Name); err != nil {
				return err
			}

			// When the update is driven purely by non-code flags (e.g. --module),
			// skip the interactive code editor and its save confirmation so those
			// changes aren't discarded by answering "No".
			editingCode := actionCode.IsSet(cmd) || !hasNonCodeFlagSet(cmd)
			if editingCode {
				if err := actionCode.OpenEditorU(
					cmd,
					&inputs.Code,
					oldAction.GetCode(),
					inputs.Name+".*.js",
				); err != nil {
					return fmt.Errorf("failed to capture input from the editor: %w", err)
				}

				if !cli.force && canPrompt(cmd) {
					var confirmed bool
					if err := prompt.AskBool("Do you want to save the action code?", &confirmed, true); err != nil {
						return fmt.Errorf("failed to capture prompt input: %w", err)
					}
					if !confirmed {
						return nil
					}
				}
			}

			updatedAction := &management.Action{
				Name:              oldAction.Name,
				SupportedTriggers: oldAction.SupportedTriggers,
			}
			if inputs.Name != "" {
				updatedAction.Name = &inputs.Name
			}
			if inputs.Code != "" {
				updatedAction.Code = &inputs.Code
			}
			if len(inputs.Dependencies) != 0 {
				updatedAction.Dependencies = inputDependenciesToActionDependencies(inputs.Dependencies)
			}
			if len(inputs.Secrets) != 0 {
				updatedAction.Secrets = inputSecretsToActionSecrets(inputs.Secrets)
			}

			if len(inputs.Modules) != 0 {
				modules, err := inputModulesToActionModules(inputs.Modules)
				if err != nil {
					return err
				}
				updatedAction.Modules = modules
			}

			if inputs.Runtime != "" {
				updatedAction.Runtime = &inputs.Runtime
			}

			if err = ansi.Waiting(func() error {
				return cli.api.Action.Update(cmd.Context(), oldAction.GetID(), updatedAction)
			}); err != nil {
				return fmt.Errorf("failed to update action with ID %q: %w", oldAction.GetID(), err)
			}

			cli.renderer.ActionUpdate(updatedAction)

			return nil
		},
	}

	cmd.Flags().BoolVar(&cli.json, "json", false, "Output in json format.")
	cmd.Flags().BoolVar(&cli.jsonCompact, "json-compact", false, "Output in compact json format.")
	cmd.Flags().BoolVar(&cli.force, "force", false, "Skip confirmation.")
	actionName.RegisterStringU(cmd, &inputs.Name, "")
	actionCode.RegisterStringU(cmd, &inputs.Code, "")
	actionDependency.RegisterStringMapU(cmd, &inputs.Dependencies, nil)
	actionSecret.RegisterStringMapU(cmd, &inputs.Secrets, nil)
	actionRuntime.RegisterStringU(cmd, &inputs.Runtime, "")
	actionModule.RegisterStringArrayU(cmd, &inputs.Modules, nil)
	dataFlag.RegisterString(cmd, &inputs.Data, "")
	schemaFlag.RegisterBool(cmd, &inputs.Schema, false)

	// --data supplies the whole payload, so it cannot be combined with the
	// granular input flags. Output flags (--json) and --schema are not affected.
	markDataExclusive(cmd)

	return cmd
}

// createActionFromJSON creates an action from a --data JSON payload.
func createActionFromJSON(cli *cli, cmd *cobra.Command, dataStr string) error {
	action, err := runJSONWrite[management.Action](cli, cmd, jsonWriteSpec{
		Method:     http.MethodPost,
		SchemaPath: "/actions/actions",
		URI:        cli.api.HTTPClient.URI("actions", "actions"),
		Data:       dataStr,
		SchemaCmd:  "auth0 actions create",
	})
	if err != nil {
		return fmt.Errorf("failed to create action: %w", err)
	}

	cli.renderer.ActionCreate(action)

	return nil
}

// updateActionFromJSON updates an action from a --data JSON payload. The endpoint
// applies PATCH semantics, so unspecified fields keep their current values.
func updateActionFromJSON(cli *cli, cmd *cobra.Command, id, dataStr string) error {
	action, err := runJSONWrite[management.Action](cli, cmd, jsonWriteSpec{
		Method:     http.MethodPatch,
		SchemaPath: "/actions/actions/{id}",
		URI:        cli.api.HTTPClient.URI("actions", "actions", id),
		Data:       dataStr,
		SchemaCmd:  "auth0 actions update",
	})
	if err != nil {
		return fmt.Errorf("failed to update action with ID %q: %w", id, err)
	}

	cli.renderer.ActionUpdate(action)

	return nil
}

// hasNonCodeFlagSet reports whether the user set any update flag other than the
// action code, so a non-code update (e.g. --module) can skip the code editor.
func hasNonCodeFlagSet(cmd *cobra.Command) bool {
	return actionName.IsSet(cmd) ||
		actionDependency.IsSet(cmd) ||
		actionSecret.IsSet(cmd) ||
		actionRuntime.IsSet(cmd) ||
		actionModule.IsSet(cmd)
}

func deleteActionCmd(cli *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "delete",
		Aliases: []string{"rm"},
		Short:   "Delete an action",
		Long: "Delete an action.\n\n" +
			"To delete interactively, use `auth0 actions delete` with no arguments.\n\n" +
			"To delete non-interactively, supply the action id and the `--force` flag to skip confirmation.",
		Example: `  auth0 actions delete
  auth0 actions rm
  auth0 actions delete <action-id>
  auth0 actions delete <action-id> --force
  auth0 actions delete <action-id> <action-id2> <action-idn>
  auth0 actions delete <action-id> <action-id2> <action-idn> --force`,
		RunE: func(cmd *cobra.Command, args []string) error {
			var ids []string
			if len(args) == 0 {
				if err := actionID.PickMany(cmd, &ids, cli.actionPickerOptions); err != nil {
					return err
				}
			} else {
				ids = args
			}

			if !cli.force && cli.agentMode {
				return errDestructiveNoConfirm
			}

			if !cli.force && canPrompt(cmd) {
				if confirmed := prompt.Confirm("Are you sure you want to proceed?"); !confirmed {
					return nil
				}
			}

			return ansi.ProgressBar("Deleting action(s)", ids, func(i int, id string) error {
				if id != "" {
					if err := cli.api.Action.Delete(cmd.Context(), id); err != nil {
						return fmt.Errorf("failed to delete Action with ID %q: %w", id, err)
					}
				}
				return nil
			})
		},
	}

	cmd.Flags().BoolVar(&cli.force, "force", false, "Skip confirmation.")

	return cmd
}

func deployActionCmd(cli *cli) *cobra.Command {
	var inputs struct {
		ID string
	}

	cmd := &cobra.Command{
		Use:   "deploy",
		Args:  cobra.MaximumNArgs(1),
		Short: "Deploy an action",
		Long: "Before an action can be bound to a flow, the action must be deployed.\n\n" +
			"The selected action will be deployed and added to the collection of available actions for flows. " +
			"Additionally, a new draft version of the deployed action will be created for future editing. " +
			"Because secrets and dependencies are tied to versions, any saved secrets or dependencies will " +
			"be available to the new draft.",
		Example: `  auth0 actions deploy
  auth0 actions deploy <action-id>
  auth0 actions deploy <action-id> --json
  auth0 actions deploy <action-id> --json-compact`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				if err := actionID.Pick(cmd, &inputs.ID, cli.unDeployedActionPickerOptions); err != nil {
					return err
				}
			} else {
				inputs.ID = args[0]
			}

			var action *management.Action

			if err := ansi.Waiting(func() (err error) {
				if _, err = cli.api.Action.Deploy(cmd.Context(), inputs.ID); err != nil {
					return fmt.Errorf("failed to deploy action with ID %q: %w", inputs.ID, err)
				}

				if action, err = cli.api.Action.Read(cmd.Context(), inputs.ID); err != nil {
					return fmt.Errorf("failed to read deployed action with ID %q: %w", inputs.ID, err)
				}

				return nil
			}); err != nil {
				return err
			}

			cli.renderer.ActionDeploy(action)

			return nil
		},
	}

	cmd.Flags().BoolVar(&cli.json, "json", false, "Output in json format.")
	cmd.Flags().BoolVar(&cli.jsonCompact, "json-compact", false, "Output in compact json format.")

	return cmd
}

func openActionCmd(cli *cli) *cobra.Command {
	var inputs struct {
		ID string
	}

	cmd := &cobra.Command{
		Use:   "open",
		Args:  cobra.MaximumNArgs(1),
		Short: "Open the settings page of an action",
		Long:  "Open an action's settings page in the Auth0 Dashboard.",
		Example: `  auth0 actions open
  auth0 actions open <action-id>`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				if err := actionID.Pick(cmd, &inputs.ID, cli.actionPickerOptions); err != nil {
					return err
				}
			} else {
				inputs.ID = args[0]
			}

			return openManageURL(cli, cli.tenant, formatActionDetailsPath(url.PathEscape(inputs.ID)))
		},
	}

	return cmd
}

func diffActionCmd(cli *cli) *cobra.Command {
	var inputs struct {
		ID       string
		version1 int
		version2 int
	}

	cmd := &cobra.Command{
		Use:   "diff [action-id]",
		Short: "Show diff between two versions of an Actions",
		Args:  cobra.MaximumNArgs(1),
		Long:  "Show code difference between two versions of an Actions",
		Example: `auth0 actions diff
  auth0 actions diff <action-id>
  auth0 actions diff <action-id> --version1 2 --version2 3`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := context.Background()
			if len(args) == 0 {
				if err := actionID.Pick(cmd, &inputs.ID, cli.actionPickerOptions); err != nil {
					return err
				}
			} else {
				inputs.ID = args[0]
			}

			// Fetch all versions (paginate).
			var allVersions []*management.ActionVersion
			page := 0
			perPage := 50
			for {
				queryParams := []management.RequestOption{
					management.Parameter("page", fmt.Sprintf("%d", page)),
					management.Parameter("per_page", fmt.Sprintf("%d", perPage)),
				}

				versionsResp, err := cli.api.Action.Versions(ctx, inputs.ID, queryParams...)
				if err != nil {
					return err
				}

				allVersions = append(allVersions, versionsResp.Versions...)

				// Check if we've retrieved all available versions using the total count.
				if len(allVersions) >= versionsResp.Total {
					break
				}
				page++
			}

			version1Set := cmd.Flags().Changed("version1")
			version2Set := cmd.Flags().Changed("version2")
			switch {
			case version1Set && version2Set:
				// Use the versions supplied via flags as-is.
			case version1Set != version2Set:
				// Exactly one version was supplied. Require both or neither so an
				// explicitly pinned version is never silently discarded (in
				// interactive mode the picker would otherwise overwrite it).
				return usageError{err: fmt.Errorf("provide both --version1 and --version2, or neither"), reason: "incompatible_flags"}
			case canPrompt(cmd):
				var err error
				inputs.version1, inputs.version2, err = pickTwoVersions(allVersions)
				if err != nil {
					return err
				}
			default:
				return usageError{err: fmt.Errorf("missing required flags in non-interactive mode: --version1 and --version2"), reason: "missing_required_flags"}
			}

			var code1, code2 string
			for _, v := range allVersions {
				if v.Number == inputs.version1 {
					code1 = v.GetCode()
				}
				if v.Number == inputs.version2 {
					code2 = v.GetCode()
				}
			}

			if code1 == "" || code2 == "" {
				return fmt.Errorf("there are %d versions for the action. "+
					"\nCould not find one of the versions: %d or %d", len(allVersions), inputs.version1, inputs.version2)
			}

			// Check if the code is identical between versions.
			if code1 == code2 {
				fmt.Printf("No differences found between v%d and v%d - the code is identical\n", inputs.version1, inputs.version2)
				return nil
			}

			printColorDiff(code1, code2, inputs.version1, inputs.version2)
			return nil
		},
	}

	cmd.Flags().IntVar(&inputs.version1, "version1", 0, "First version number (baseline) to compare.")
	cmd.Flags().IntVar(&inputs.version2, "version2", 0, "Second version number to compare against.")

	return cmd
}

// listActions fetches every page of actions matching the given options.
func (c *cli) listActions(ctx context.Context, opts ...management.RequestOption) ([]*management.Action, error) {
	var actions []*management.Action

	for page := 0; ; page++ {
		pageOpts := append([]management.RequestOption{
			management.PerPage(defaultPageSize),
			management.Page(page),
		}, opts...)

		list, err := c.api.Action.List(ctx, pageOpts...)
		if err != nil {
			return nil, err
		}

		actions = append(actions, list.Actions...)

		if len(list.Actions) == 0 || len(actions) >= list.Total {
			return actions, nil
		}
	}
}

func (c *cli) actionPickerOptions(ctx context.Context) (pickerOptions, error) {
	list, err := c.listActions(ctx)
	if err != nil {
		return nil, err
	}

	var opts pickerOptions
	for _, r := range list {
		label := fmt.Sprintf("%s %s", r.GetName(), ansi.Faint("("+r.GetID()+")"))

		opts = append(opts, pickerOption{value: r.GetID(), label: label})
	}

	if len(opts) == 0 {
		return nil, errors.New("there are currently no actions to choose from. Create one by running: `auth0 actions create`")
	}

	return opts, nil
}

func (c *cli) unDeployedActionPickerOptions(ctx context.Context) (pickerOptions, error) {
	list, err := c.listActions(ctx, management.Parameter("deployed", "false"))
	if err != nil {
		return nil, fmt.Errorf("failed to list actions: %w", err)
	}

	var opts pickerOptions
	for _, r := range list {
		label := fmt.Sprintf("%s %s", r.GetName(), ansi.Faint("("+r.GetID()+")"))

		opts = append(opts, pickerOption{value: r.GetID(), label: label})
	}

	if len(opts) == 0 {
		return nil, errors.New("there are currently no actions to deploy")
	}

	return opts, nil
}

func (c *cli) actionEditorHint() {
	c.renderer.Infof("%s Once you close the editor, the action will be saved. To cancel, press CTRL+C.", ansi.Faint("Hint:"))
}

func formatActionDetailsPath(id string) string {
	if len(id) == 0 {
		return ""
	}
	return fmt.Sprintf("actions/library/details/%s", id)
}

func filterOutDeprecatedActionTriggers(list []*management.ActionTrigger) []*management.ActionTrigger {
	res := []*management.ActionTrigger{}
	for _, t := range list {
		if t.GetStatus() == "CURRENT" {
			res = append(res, t)
		}
	}
	return res
}

func getCurrentTriggers(ctx context.Context, cli *cli) ([]*management.ActionTrigger, error) {
	var triggers []*management.ActionTrigger

	if err := ansi.Waiting(func() error {
		list, err := cli.api.Action.Triggers(ctx)
		if err != nil {
			return err
		}

		triggers = list.Triggers

		return nil
	}); err != nil {
		return nil, err
	}

	return filterOutDeprecatedActionTriggers(triggers), nil
}

func actionTemplate(key string) string {
	t, exists := actionTemplates[key]
	if exists {
		return t
	}
	return actionTemplateEmpty
}

func inputDependenciesToActionDependencies(dependencies map[string]string) *[]management.ActionDependency {
	actionDependencyList := make([]management.ActionDependency, 0)

	for name, version := range dependencies {
		actionDependencyList = append(actionDependencyList, management.ActionDependency{
			Name:    auth0.String(name),
			Version: auth0.String(version),
		})
	}

	return &actionDependencyList
}

func inputSecretsToActionSecrets(secrets map[string]string) *[]management.ActionSecret {
	actionSecrets := make([]management.ActionSecret, 0)

	for name, value := range secrets {
		actionSecrets = append(actionSecrets, management.ActionSecret{
			Name:  auth0.String(name),
			Value: auth0.String(value),
		})
	}

	return &actionSecrets
}

// inputModulesToActionModules parses repeatable --module flag values into the
// action's Modules payload. Each value is a comma-separated set of key=value
// pairs whose keys mirror the Management API field names: module_id and
// module_version_id, both required. The API identifies the version to attach by
// its UUID (module_version_id); the version number is derived server-side and
// returned on read, so it is not accepted as input here.
func inputModulesToActionModules(modules []string) (*[]management.ActionModules, error) {
	actionModules := make([]management.ActionModules, 0, len(modules))

	for _, raw := range modules {
		var module management.ActionModules

		for _, pair := range strings.Split(raw, ",") {
			key, value, found := strings.Cut(pair, "=")
			key = strings.TrimSpace(key)
			value = strings.TrimSpace(value)
			if !found || key == "" || value == "" {
				return nil, usageError{err: fmt.Errorf("invalid --module value %q: expected comma-separated key=value pairs (e.g. \"module_id=<uuid>,module_version_id=<uuid>\")", raw), reason: "invalid_flag_value"}
			}

			switch key {
			case "module_id":
				module.ModuleID = auth0.String(value)
			case "module_version_id":
				module.ModuleVersionID = auth0.String(value)
			default:
				return nil, usageError{err: fmt.Errorf("invalid --module value %q: unknown key %q (supported keys: module_id, module_version_id)", raw, key), reason: "invalid_flag_value"}
			}
		}

		if module.ModuleID == nil {
			return nil, usageError{err: fmt.Errorf("invalid --module value %q: module_id is required", raw), reason: "invalid_flag_value"}
		}
		if module.ModuleVersionID == nil {
			return nil, usageError{err: fmt.Errorf("invalid --module value %q: module_version_id is required (the UUID of a specific module version)", raw), reason: "invalid_flag_value"}
		}

		actionModules = append(actionModules, module)
	}

	return &actionModules, nil
}

func printColorDiff(code1, code2 string, fromVersion, toVersion int) {
	diff := difflib.UnifiedDiff{
		A:        difflib.SplitLines(code1),
		B:        difflib.SplitLines(code2),
		FromFile: fmt.Sprintf("v%d", fromVersion),
		ToFile:   fmt.Sprintf("v%d", toVersion),
		Context:  3,
	}
	text, _ := difflib.GetUnifiedDiffString(diff)

	if text == "" {
		fmt.Printf("No differences found between v%d and v%d - the code is identical\n", fromVersion, toVersion)
		return
	}

	fmt.Printf("Comparing v%d → v%d:\n\n", fromVersion, toVersion)

	for _, line := range difflib.SplitLines(text) {
		switch {
		case len(line) > 0 && line[0] == '+':
			fmt.Print(ansi.Green(line)) // Green for additions.
		case len(line) > 0 && line[0] == '-':
			fmt.Print(ansi.Red(line)) // Red for deletions.
		case len(line) > 0 && line[0] == '@':
			fmt.Print(ansi.Cyan(line)) // Cyan for hunk headers.
		default:
			fmt.Println(line) // Default color.
		}
	}
}

func pickTwoVersions(versions []*management.ActionVersion) (int, int, error) {
	if len(versions) < 2 {
		return 0, 0, fmt.Errorf("need at least 2 versions to compare, found only %d version. Create more versions to enable comparison", len(versions))
	}

	// Build version options with clear labels showing version numbers, IDs, and deployment status.
	versionOptions := make([]string, len(versions))
	versionNumbers := make([]int, len(versions))

	for i, v := range versions {
		versionNumbers[i] = v.Number
		deployedStatus := ""
		if v.Deployed {
			deployedStatus = " [DEPLOYED]"
		} else {
			deployedStatus = " [DRAFT]"
		}

		versionID := *v.ID

		versionOptions[i] = fmt.Sprintf("v%d (%s)%s", v.Number, versionID, deployedStatus)
	}

	var fromVersionStr, toVersionStr string

	// Ask for first version (baseline).
	if err := prompt.AskOne(&survey.Question{
		Name: "fromVersion",
		Prompt: &survey.Select{
			Message: "Select the first version (baseline):",
			Options: versionOptions,
		},
		Validate: survey.Required,
	}, &fromVersionStr); err != nil {
		return 0, 0, handleInputError(err)
	}

	// Find the selected "from" version number.
	var selectedFromVersion int
	for i, option := range versionOptions {
		if option == fromVersionStr {
			selectedFromVersion = versionNumbers[i]
			break
		}
	}

	// Build filtered options for "to" version (excluding the already selected "from" version).
	var filteredToOptions []string
	var filteredToNumbers []int
	for i, option := range versionOptions {
		if versionNumbers[i] != selectedFromVersion {
			filteredToOptions = append(filteredToOptions, option)
			filteredToNumbers = append(filteredToNumbers, versionNumbers[i])
		}
	}

	// Ask for second version (comparison target) - only show remaining options.
	if err := prompt.AskOne(&survey.Question{
		Name: "toVersion",
		Prompt: &survey.Select{
			Message: "Select the second version (to compare against):",
			Options: filteredToOptions,
		},
		Validate: survey.Required,
	}, &toVersionStr); err != nil {
		return 0, 0, handleInputError(err)
	}

	// Find the selected "to" version number from filtered options.
	var selectedToVersion int
	for i, option := range filteredToOptions {
		if option == toVersionStr {
			selectedToVersion = filteredToNumbers[i]
			break
		}
	}

	return selectedFromVersion, selectedToVersion, nil
}
