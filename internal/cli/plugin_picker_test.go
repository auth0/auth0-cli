package cli

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/plugins/devlink"
	"github.com/auth0/auth0-cli/internal/plugins/registry"
	"github.com/auth0/auth0-cli/internal/plugins/registry/registrytest"
)

// pickerEnv is an environment for the plugin pickers. Its registry lists
// auth0/checkmate, whose latest version is the beta 1.1.0-beta.1, and auth0/other,
// which is stable.
type pickerEnv struct {
	*pluginEnv

	// Offered holds the lines of each picker that was shown.
	offered [][]string

	// Choose picks the line that contains the text. When it is empty, the picker
	// fails the test, because the command must not show one.
	choose string

	// Cancel is returned by the picker instead of a choice, when it is set.
	cancel error
}

func newPickerEnv(t *testing.T) *pickerEnv {
	t.Helper()

	e := newPluginEnv(t)
	checkmate := []registry.VersionRecord{e.release("1.0.0", withAsks), e.release("1.1.0-beta.1", withAsks)}
	other := e.releaseAs(pluginOtherID, e.platform, "2.0.0", withAsks)

	e.publish(e.index(checkmate...).AddPlugin(pluginWithDescription(pluginOtherID, "Fine", other)))

	p := &pickerEnv{pluginEnv: e}
	e.svc.picker = func(labels []string) (string, error) {
		p.offered = append(p.offered, labels)

		if p.cancel != nil {
			return "", p.cancel
		}

		if p.choose == "" {
			t.Error("a picker was shown and should not have been")

			return "", errors.New("unexpected picker")
		}

		for _, label := range labels {
			if strings.Contains(label, p.choose) {
				return label, nil
			}
		}

		t.Errorf("no line contains %q: %q", p.choose, labels)

		return "", errors.New("nothing to choose")
	}

	return p
}

func TestPickers_Install(t *testing.T) {
	t.Run("lists the plugins of the registry with version, tag, description and installed marker", func(t *testing.T) {
		p := newPickerEnv(t)
		p.installPlugin(pluginOtherID, "")
		p.answer("y\n")
		p.choose = "auth0/checkmate"

		require.NoError(t, p.run("plugin", "install", "--tenant", pluginTestTenant))

		require.Len(t, p.offered, 1)
		assert.Equal(t, []string{
			"auth0/checkmate  1.1.0-beta.1 [beta]  Test plugin auth0/checkmate",
			"auth0/other  2.0.0  Fine  (installed)",
		}, p.offered[0])
	})

	t.Run("installs the plugin that was chosen and names the stability on the consent screen", func(t *testing.T) {
		p := newPickerEnv(t)
		p.answer("y\n")
		p.choose = "auth0/checkmate"

		require.NoError(t, p.run("plugin", "install", "--tenant", pluginTestTenant))

		assert.Equal(t, []string{pluginTestID}, p.installedIDs())
		assert.Equal(t, "1.1.0-beta.1", p.activeVersion(pluginTestID))
		assert.Contains(t, p.stderr.String(), "Stability  beta, not a stable release")
		assert.Contains(t, p.stderr.String(), "Installed auth0/checkmate 1.1.0-beta.1.")
		assert.Contains(t, p.approvedHashes(pluginTestID), pluginTestTenant)
	})

	t.Run("a choice goes through the same name check as an argument", func(t *testing.T) {
		p := newPickerEnv(t)
		p.republish(p.index(p.release("1.0.0")).AddPlugin(registrytest.NewPlugin("auth0/login", p.releaseAs("auth0/login", p.platform, "1.0.0"))))
		p.answer("y\n")
		p.choose = "auth0/login"

		err := p.run("plugin", "install", "--tenant", pluginTestTenant)

		require.Error(t, err)
		assert.Contains(t, err.Error(), `auth0 already has a command named "login"`)
		assert.Empty(t, p.installedIDs())
	})

	t.Run("a cancelled picker installs nothing", func(t *testing.T) {
		p := newPickerEnv(t)
		p.answer("y\n")
		p.cancel = errors.New("interrupt")

		err := p.run("plugin", "install", "--tenant", pluginTestTenant)

		require.ErrorContains(t, err, "interrupt")
		assert.Empty(t, p.installedIDs())
	})

	t.Run("an empty registry says so and succeeds", func(t *testing.T) {
		p := newPickerEnv(t)
		p.republish(registrytest.NewIndexBuilder())
		p.answer("y\n")

		require.NoError(t, p.run("plugin", "install", "--tenant", pluginTestTenant))

		assert.Empty(t, p.offered)
		assert.Contains(t, p.stderr.String(), "There are no plugins in the registry.")
		assert.Empty(t, p.stdout.String())
		assert.Empty(t, p.installedIDs())
	})

	t.Run("an argument installs without a picker", func(t *testing.T) {
		p := newPickerEnv(t)
		p.answer("y\n")

		require.NoError(t, p.run("plugin", "install", "checkmate@1.0.0", "--tenant", pluginTestTenant))

		assert.Empty(t, p.offered)
		assert.Equal(t, "1.0.0", p.activeVersion(pluginTestID))
	})

	t.Run("an exact prerelease installs and pins", func(t *testing.T) {
		p := newPickerEnv(t)
		p.answer("y\n")

		require.NoError(t, p.run("plugin", "install", "checkmate@1.1.0-beta.1", "--tenant", pluginTestTenant))

		installed, err := p.svc.store.List()
		require.NoError(t, err)
		require.Len(t, installed, 1)
		assert.Equal(t, "1.1.0-beta.1", installed[0].Active)
		assert.True(t, installed[0].Pinned)
	})
}

func TestPickers_Info(t *testing.T) {
	t.Run("shows the plugin that was chosen", func(t *testing.T) {
		p := newPickerEnv(t)
		p.Terminal = true
		p.choose = "auth0/other"

		require.NoError(t, p.run("plugin", "info", "--json"))

		require.Len(t, p.offered, 1)
		assert.Equal(t, []string{
			"auth0/checkmate  1.1.0-beta.1 [beta]  Test plugin auth0/checkmate",
			"auth0/other  2.0.0  Fine",
		}, p.offered[0], "info does not mark the installed plugins")
		assert.Equal(t, "auth0/other", p.jsonObject()["id"])
		assert.Equal(t, "stable", p.jsonObject()["stability"])
	})

	t.Run("shows the beta tag of a chosen beta", func(t *testing.T) {
		p := newPickerEnv(t)
		p.Terminal = true
		p.choose = "auth0/checkmate"

		require.NoError(t, p.run("plugin", "info"))

		assert.Regexp(t, `VERSION\s+1\.1\.0-beta\.1 \[beta\]`, p.stdout.String())
		assert.Regexp(t, `VERSIONS\s+1\.1\.0-beta\.1 \[beta\] \(latest\), 1\.0\.0`, p.stdout.String())
	})

	t.Run("a cancelled picker shows nothing", func(t *testing.T) {
		p := newPickerEnv(t)
		p.Terminal = true
		p.cancel = errors.New("interrupt")

		require.ErrorContains(t, p.run("plugin", "info"), "interrupt")
		assert.Empty(t, p.stdout.String())
	})

	t.Run("an empty registry says so and succeeds", func(t *testing.T) {
		p := newPickerEnv(t)
		p.republish(registrytest.NewIndexBuilder())
		p.Terminal = true

		require.NoError(t, p.run("plugin", "info"))

		assert.Empty(t, p.offered)
		assert.Contains(t, p.stderr.String(), "There are no plugins in the registry.")
	})

	t.Run("an argument shows without a picker", func(t *testing.T) {
		p := newPickerEnv(t)
		p.Terminal = true

		require.NoError(t, p.run("plugin", "info", "other", "--json"))

		assert.Empty(t, p.offered)
		assert.Equal(t, "auth0/other", p.jsonObject()["id"])
	})
}

func TestPickers_Update(t *testing.T) {
	// The environment has the beta 1.0.0-beta.1 of the test plugin pinned, and the
	// registry lists the beta 1.0.0-beta.2 after it.
	newEnv := func(t *testing.T) *pickerEnv {
		t.Helper()

		e := newPluginEnv(t)
		first, second := e.release("1.0.0-beta.1", withAsks), e.release("1.0.0-beta.2", withAsks)
		e.publish(e.index(first))
		e.install("1.0.0-beta.1")
		e.republish(e.index(first, second))

		p := &pickerEnv{pluginEnv: e}
		e.svc.picker = func(labels []string) (string, error) {
			p.offered = append(p.offered, labels)

			if p.choose == "" {
				t.Error("a picker was shown and should not have been")
			}

			return labels[0], nil
		}

		return p
	}

	t.Run("lists the installed plugins and updates the one that was chosen", func(t *testing.T) {
		p := newEnv(t)
		p.answer("y\n")
		p.choose = "auth0/checkmate"

		require.NoError(t, p.run("plugin", "update", "--tenant", pluginTestTenant))

		assert.Equal(t, [][]string{{"auth0/checkmate  1.0.0-beta.1 [beta]  Test plugin auth0/checkmate  (pinned)"}}, p.offered)
		assert.Equal(t, "1.0.0-beta.2", p.activeVersion(pluginTestID))
		assert.Contains(t, p.stderr.String(), "Updated auth0/checkmate from 1.0.0-beta.1 to 1.0.0-beta.2.")
	})

	t.Run("nothing installed says so and succeeds", func(t *testing.T) {
		e := newPluginEnv(t)
		e.publish(e.index(e.release("1.0.0")))
		e.answer("y\n")
		e.svc.picker = func([]string) (string, error) {
			t.Error("a picker was shown and should not have been")

			return "", errors.New("unexpected picker")
		}

		require.NoError(t, e.run("plugin", "update", "--tenant", pluginTestTenant))

		assert.Contains(t, e.stderr.String(), "There are no installed plugins to update.")
	})

	t.Run("an argument or --all updates without a picker", func(t *testing.T) {
		p := newEnv(t)
		p.answer("y\n")

		require.NoError(t, p.run("plugin", "update", "checkmate", "--tenant", pluginTestTenant))
		assert.Equal(t, "1.0.0-beta.2", p.activeVersion(pluginTestID))

		require.NoError(t, p.run("plugin", "update", "--all", "--tenant", pluginTestTenant))
		assert.Empty(t, p.offered)
	})

	t.Run("a name together with --all is still refused", func(t *testing.T) {
		p := newEnv(t)
		p.answer("y\n")

		err := p.run("plugin", "update", "checkmate", "--all")

		require.ErrorContains(t, err, "give the name of one plugin, or use --all to update every plugin")
		assertValidationError(t, err, "plugin_update_target")
		assert.Empty(t, p.offered)
	})
}

func TestPickers_Uninstall(t *testing.T) {
	newEnv := func(t *testing.T) *pickerEnv {
		t.Helper()

		p := newPickerEnv(t)
		p.installPlugin(pluginTestID, "")
		p.installPlugin(pluginOtherID, "")

		return p
	}

	t.Run("lists the installed plugins, asks, and uninstalls the one that was chosen", func(t *testing.T) {
		p := newEnv(t)
		p.Terminal, p.Confirm = true, true
		p.choose = "auth0/other"

		require.NoError(t, p.run("plugin", "uninstall"))

		assert.Equal(t, [][]string{{
			"auth0/checkmate  1.1.0-beta.1 [beta]  Test plugin auth0/checkmate",
			"auth0/other  2.0.0  Test plugin auth0/other",
		}}, p.offered)
		assert.Equal(t, []string{"Are you sure you want to uninstall auth0/other? This removes every version and its approvals."}, p.Confirmations)
		assert.Equal(t, []string{pluginTestID}, p.installedIDs())
	})

	t.Run("a refused confirmation keeps the plugin", func(t *testing.T) {
		p := newEnv(t)
		p.Terminal, p.Confirm = true, false
		p.choose = "auth0/other"

		require.NoError(t, p.run("plugin", "uninstall"))

		assert.Len(t, p.installedIDs(), 2)
		assert.Contains(t, p.stderr.String(), "auth0/other was not uninstalled.")
	})

	t.Run("a cancelled picker keeps everything", func(t *testing.T) {
		p := newEnv(t)
		p.Terminal, p.Confirm = true, true
		p.cancel = errors.New("interrupt")

		require.ErrorContains(t, p.run("plugin", "uninstall"), "interrupt")
		assert.Len(t, p.installedIDs(), 2)
		assert.Empty(t, p.Confirmations)
	})

	t.Run("nothing installed says so and succeeds", func(t *testing.T) {
		p := newPickerEnv(t)
		p.Terminal = true

		require.NoError(t, p.run("plugin", "uninstall"))

		assert.Empty(t, p.offered)
		assert.Contains(t, p.stderr.String(), "There are no installed plugins to uninstall.")
	})

	t.Run("an argument uninstalls without a picker", func(t *testing.T) {
		p := newEnv(t)
		p.Terminal, p.Confirm = true, true

		require.NoError(t, p.run("plugin", "uninstall", "other"))

		assert.Empty(t, p.offered)
		assert.Equal(t, []string{pluginTestID}, p.installedIDs())
	})
}

// TestPickers_NeedATerminal checks that a command without a plugin fails with a
// clear error, and shows no picker, whenever a prompt cannot really run.
func TestPickers_NeedATerminal(t *testing.T) {
	const (
		search = "List the available plugins with auth0 plugin search"
		list   = "List the installed plugins with auth0 plugin list"
		target = "give the name of one plugin, or use --all to update every plugin"
	)

	commands := []struct {
		name    string
		args    []string
		want    string
		reason  string
		install bool
	}{
		{"install", []string{"plugin", "install"}, "a plugin name or ID is required: for example auth0 plugin install checkmate. " + search, "missing_required_args", false},
		{"info", []string{"plugin", "info"}, "a plugin name or ID is required: for example auth0 plugin info checkmate. " + search, "missing_required_args", false},
		{"update", []string{"plugin", "update"}, target, "plugin_update_target", true},
		{"uninstall", []string{"plugin", "uninstall"}, "a plugin name or ID is required: for example auth0 plugin uninstall checkmate. " + list, "missing_required_args", true},
		{"remove", []string{"plugin", "remove"}, "a plugin name or ID is required: for example auth0 plugin uninstall checkmate. " + list, "missing_required_args", true},
	}

	situations := []struct {
		name     string
		terminal bool
		extra    []string
	}{
		{"no terminal", false, nil},
		{"--no-input at a terminal", true, []string{"--no-input"}},
		{"agent mode at a terminal", true, []string{"--agent-mode"}},
	}

	for _, command := range commands {
		for _, situation := range situations {
			t.Run(command.name+" with "+situation.name, func(t *testing.T) {
				p := newPickerEnv(t)
				p.Terminal, p.Confirm = situation.terminal, true

				if command.install {
					p.installPlugin(pluginTestID, "")
				}

				before := p.installedIDs()

				err := p.run(append(append([]string{}, command.args...), situation.extra...)...)

				require.Error(t, err)
				assert.Equal(t, command.want, err.Error())
				assertValidationError(t, err, command.reason)
				assert.Empty(t, p.offered)
				assert.Empty(t, p.Confirmations)
				assert.Equal(t, before, p.installedIDs())
			})
		}
	}
}

func TestWithLinkedChoices(t *testing.T) {
	choices := []pluginChoice{
		{label: "auth0/checkmate  1.0.0", id: "auth0/checkmate"},
		{label: "auth0/other  2.0.0", id: "auth0/other"},
	}

	links := map[string]devlink.Link{
		"auth0/checkmate": {},
		"auth0/zeta":      {},
		"auth0/alpha":     {},
	}

	got := withLinkedChoices(choices, links)

	require.Len(t, got, 4)
	assert.Equal(t, "auth0/checkmate  1.0.0  (linked)", got[0].label, "a listed plugin that is linked is marked")
	assert.Equal(t, "auth0/other  2.0.0", got[1].label)
	assert.Equal(t, "auth0/alpha  (linked)", got[2].label, "a linked plugin that the registry does not list is added, by ID")
	assert.Equal(t, "auth0/alpha", got[2].id)
	assert.Equal(t, "auth0/zeta", got[3].id)

	assert.Empty(t, withLinkedChoices(nil, nil), "nothing linked adds nothing")
	assert.Len(t, withLinkedChoices([]pluginChoice{{label: "a", id: "auth0/a"}}, nil), 1)
}

func TestPickers_ReportAServiceError(t *testing.T) {
	for _, command := range []string{"install", "info", "update", "uninstall"} {
		t.Run(command, func(t *testing.T) {
			p := newPickerEnv(t)
			p.Terminal = false

			broken := errors.New("the plugin directory cannot be used")
			p.cli.plugins = func() (*pluginService, error) { return nil, broken }

			err := p.run("plugin", command)

			require.ErrorIs(t, err, broken, "the error of the service is not hidden behind a missing name")
			assert.Empty(t, p.offered)
		})
	}
}

func TestPickers_BuildTheServiceOnce(t *testing.T) {
	counted := func(p *pickerEnv) *int {
		builds := 0
		inner := p.cli.plugins

		p.cli.plugins = func() (*pluginService, error) {
			builds++

			return inner()
		}

		return &builds
	}

	tests := []struct {
		name  string
		setup func(p *pickerEnv)
		args  []string
	}{
		{"install with a picker", func(p *pickerEnv) {}, []string{"plugin", "install", "--tenant", pluginTestTenant}},
		{"install with a name", func(p *pickerEnv) {}, []string{"plugin", "install", "checkmate@1.0.0", "--tenant", pluginTestTenant}},
		{"update with a picker", func(p *pickerEnv) { p.installPlugin(pluginTestID, "1.0.0") }, []string{"plugin", "update", "--tenant", pluginTestTenant}},
		{"update with a name", func(p *pickerEnv) { p.installPlugin(pluginTestID, "1.0.0") }, []string{"plugin", "update", "checkmate", "--tenant", pluginTestTenant}},
		{"update of everything", func(p *pickerEnv) { p.installPlugin(pluginTestID, "1.0.0") }, []string{"plugin", "update", "--all", "--tenant", pluginTestTenant}},
		{"uninstall with a picker", func(p *pickerEnv) { p.installPlugin(pluginTestID, "1.0.0") }, []string{"plugin", "uninstall", "--force"}},
		{"info with a picker", func(p *pickerEnv) {}, []string{"plugin", "info"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			p := newPickerEnv(t)
			test.setup(p)
			p.answer("y\n")
			p.choose = "auth0/checkmate"

			builds := counted(p)

			// Registering the commands of the plugins asks for the store, which is a
			// call that a build outside of the tests does not make.
			require.NoError(t, p.run("plugin", "--help"))

			registered := *builds

			require.NoError(t, p.run(test.args...))

			assert.Equal(t, 2*registered+1, *builds, "the plugin service is built once for the command")
		})
	}
}
