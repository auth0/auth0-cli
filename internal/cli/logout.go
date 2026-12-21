package cli

import (
	"fmt"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/auth0/auth0-cli/internal/keyring"
	"github.com/auth0/auth0-cli/internal/plugins/approvals"
)

func logoutCmd(cli *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "logout",
		Args:  cobra.MaximumNArgs(1),
		Short: "Log out of a tenant's session",
		Long:  "Log out of a tenant's session.",
		Example: `  auth0 logout
  auth0 logout <tenant>
  auth0 logout "example.us.auth0.com"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			selectedTenant, err := selectValidTenantFromConfig(cli, cmd, args)
			if err != nil {
				return err
			}

			// The approvals go first, so that a failure leaves the tenant logged in and
			// logging out can be tried again. Consent never outlives the session it
			// was given in.
			//
			// A plugins directory that is not absolute is never used, so there is
			// nothing in it to remove, and logging out must still work.
			if pluginsDir := cli.Config.PluginsDir(); filepath.IsAbs(pluginsDir) {
				pluginApprovals := &approvals.Approvals{Dir: pluginsDir}
				if err := pluginApprovals.RemoveTenant(selectedTenant); err != nil {
					return fmt.Errorf("failed to remove the plugin approvals of the tenant %q: %w", selectedTenant, err)
				}
			}

			if err := cli.Config.RemoveTenant(selectedTenant); err != nil {
				return fmt.Errorf("failed to log out from the tenant %q: %w", selectedTenant, err)
			}

			if err := keyring.DeleteSecretsForTenant(selectedTenant); err != nil {
				return fmt.Errorf("failed to delete tenant secrets: %w", err)
			}

			cli.renderer.Infof("Successfully logged out from tenant: %s", selectedTenant)
			return nil
		},
	}

	cmd.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		_ = cmd.Flags().MarkHidden("tenant")
		cmd.Parent().HelpFunc()(cmd, args)
	})

	return cmd
}
