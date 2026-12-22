package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/spf13/cobra"
)

const (
	docsPath = "./docs/"

	associatedCommandsFragment = `{{range .AssociatedCommands}}- [{{.CommandPath}}]({{ link .CommandPath }}) - {{.Short}}
{{end}}`

	parentPageTemplate = `---
layout: default
has_toc: false
{{- if eq .HasRunnableChildren true }}
has_children: true
{{- end}}
{{- if ne .ParentCommandPath "" }}
parent: {{.ParentCommandPath}}
{{- end}}
---
# {{.Name}}

{{.Description}}

## Commands

%s
`

	homepageTemplate = `---
layout: home
has_toc: false
---

![Auth0 CLI](https://cdn.auth0.com/website/cdts/banners/auth0-cli-banner.png)

Build, manage and test your [Auth0](https://auth0.com/) integrations from the command line.

## Installation

### Linux and macOS

Install via [Homebrew](https://brew.sh/):

{{ wrapWithBackticks "brew install auth0" }}

{: .note }
The CLI is now available in the official Homebrew core, so a custom tap is no longer needed. If you previously installed via the ` + "`" + `auth0/auth0-cli` + "`" + ` tap, migrate with:

{{ wrapWithBackticks "brew uninstall auth0 && brew untap auth0/auth0-cli\nbrew install auth0" }}

Install via [cURL](https://curl.se/):

Download the binary, which is placed in ` + "`" + `./auth0` + "`" + `:

{{ wrapWithBackticks "curl -sSfL https://raw.githubusercontent.com/auth0/auth0-cli/main/install.sh | sh -s -- -b ." }}

Optionally, to run the binary from any directory, move it to a place in your ` + "`" + `$PATH` + "`" + `:

{{ wrapWithBackticks "sudo mv ./auth0 /usr/local/bin" }}

### Windows

Install via [Scoop](https://scoop.sh/):

{{ wrapWithBackticks "scoop install auth0" }}

{: .note }
The CLI is now available in the official Scoop ` + "`" + `main` + "`" + ` bucket (enabled by default), so a custom bucket is no longer needed. If you previously installed from the ` + "`" + `auth0/scoop-auth0-cli` + "`" + ` bucket, migrate with:

{{ wrapWithBackticks "scoop uninstall auth0 && scoop bucket rm auth0\nscoop install auth0" }}

Install via [Powershell](https://learn.microsoft.com/en-us/powershell/):

{{ wrapWithBackticks ` + "`" + `#fetch latest release information
$apiUrl = "https://api.github.com/repos/auth0/auth0-cli/releases/latest"
$latestRelease = Invoke-RestMethod -Uri $apiUrl
$latestVersion = $latestRelease.tag_name
$version = $latestVersion -replace "^v"
# Download the binary to the current folder
Invoke-WebRequest "https://github.com/auth0/auth0-cli/releases/download/${latestVersion}/auth0-cli_${version}_Windows_x86_64.zip" -OutFile ".\auth0.zip"
Expand-Archive ".\auth0.zip" .\
# To be able to run the binary from any directory, make sure you add it to your '$PATH'
[System.Environment]::SetEnvironmentVariable('PATH', $Env:PATH + ";${pwd}")` + "`" + ` }}

### Go

Install via [Go](https://go.dev/):

{{ wrapWithBackticks "go install github.com/auth0/auth0-cli/cmd/auth0@latest" }}

### Manual

1. Download the appropriate binary for your environment from the [latest release](https://github.com/auth0/auth0-cli/releases/latest/)
2. Extract the archive
3. Run ` + "`./auth0`" + `

Autocompletion instructions for supported platforms available by running ` + "`auth0 completion -h`" + `

## Installing the Beta

Want to try pre-release features? Install the beta build instead of the stable release.

{: .warning }
This is a **beta release** of the Auth0 CLI and is not yet generally available. Features and behavior may change before the final release.

{: .warning }
The beta release does not fully support the interactive **device authorization** login flow (` + "`" + `auth0 login` + "`" + ` as a user). We recommend authenticating with **machine-to-machine (M2M)** client credentials while using the beta. See [Authenticating to Your Tenant](#authenticating-to-your-tenant) for details.

### Beta on Linux and macOS

Install via [Homebrew](https://brew.sh/):

{{ wrapWithBackticks "brew tap auth0/auth0-cli && brew install auth0-beta" }}

The ` + "`" + `auth0-beta` + "`" + ` formula installs the beta build as the ` + "`" + `auth0` + "`" + ` binary. Run it with ` + "`" + `auth0` + "`" + ` once installed.

Install via [cURL](https://curl.se/):

Download the binary, which is placed in ` + "`" + `./auth0` + "`" + `:

{{ wrapWithBackticks "curl -sSfL https://raw.githubusercontent.com/auth0/auth0-cli/beta/install.sh | sh -s -- -b ." }}

Optionally, to run the binary from any directory, move it to a place in your ` + "`" + `$PATH` + "`" + `:

{{ wrapWithBackticks "sudo mv ./auth0 /usr/local/bin" }}

### Beta on Windows

Install via [Scoop](https://scoop.sh/):

{{ wrapWithBackticks "scoop bucket add auth0 https://github.com/auth0/scoop-auth0-cli.git\nscoop install auth0-beta" }}

The ` + "`" + `auth0-beta` + "`" + ` manifest installs the beta build as the ` + "`" + `auth0` + "`" + ` binary. Run it with ` + "`" + `auth0` + "`" + ` once installed.

Install via [Powershell](https://learn.microsoft.com/en-us/powershell/):

{{ wrapWithBackticks ` + "`" + `#fetch latest beta release information
$latestRelease = (Invoke-RestMethod -Uri "https://api.github.com/repos/auth0/auth0-cli/releases") | Where-Object { $_.prerelease -eq $true } | Select-Object -First 1
$latestVersion = $latestRelease.tag_name
$version = $latestVersion -replace "^v"
# Download the binary to the current folder
Invoke-WebRequest -Uri "https://github.com/auth0/auth0-cli/releases/download/${latestVersion}/auth0-cli_${version}_Windows_x86_64.zip" -OutFile ".\auth0.zip"
Expand-Archive ".\auth0.zip" .\` + "`" + ` }}

### Beta with Go

{{ wrapWithBackticks ` + "`" + `# Make sure your $GOPATH/bin is exported on your $PATH
# to be able to run the binary from any directory.

# Latest beta code (tip of the beta branch):
go install github.com/auth0/auth0-cli/cmd/auth0@beta

# Or a specific published beta release (reproducible):
# See https://github.com/auth0/auth0-cli/releases for available tags.
go install github.com/auth0/auth0-cli/cmd/auth0@v1.41.0-beta.1` + "`" + ` }}

{: .note }
Do not use ` + "`" + `@latest` + "`" + ` for the beta. Go's ` + "`" + `@latest` + "`" + ` skips pre-release versions, so it always resolves to the stable release instead of a beta.

### Beta manual install

Download the appropriate binary for your environment from the [releases page](https://github.com/auth0/auth0-cli/releases) and select the most recent pre-release. Then follow the same extraction and ` + "`" + `PATH` + "`" + ` steps described in the Manual section above and run ` + "`" + `./auth0` + "`" + `.

## Authenticating to Your Tenant

Authenticating to your Auth0 tenant is required for most functions of the CLI. It can be initiated by running:

{{ wrapWithBackticks "auth0 login" }}

There are two ways to authenticate:

- **As a user** - Recommended when invoking on a personal machine or other interactive environment. Facilitated by [device authorization](https://auth0.com/docs/get-started/authentication-and-authorization-flow/device-authorization-flow) flow.
- **As a machine** - Recommended when running on a server or non-interactive environments (ex: CI). Facilitated by [client credentials](https://auth0.com/docs/get-started/authentication-and-authorization-flow/client-credentials-flow) flow. Flags available for bypassing interactive shell.

{: .warning }
Authenticating as a user is not supported for **private cloud** tenants. Instead, those users should authenticate with client credentials.

## Discovering and Scripting Commands

Run ` + "`auth0 commands`" + ` to see every command in a tree, or ` + "`auth0 commands --flat`" + ` for a flat list that is easy to scan. Add ` + "`--json`" + ` (optionally with ` + "`--detailed`" + `) for a machine-readable representation.

The help for any command can also be emitted as JSON by combining ` + "`--help`" + ` with ` + "`--json`" + `, for example ` + "`auth0 apps create --help --json`" + `. Setting the ` + "`AUTH0_AGENT_MODE=1`" + ` environment variable makes help emit JSON without needing to pass ` + "`--json`" + `, which is convenient for scripts and AI agents.

## Available Commands

%s
`

	commandPageTemplate = `---
layout: default
{{- if ne .ParentCommandPath "auth0" }}
parent: {{.ParentCommandPath}}
{{- end}}
has_toc: false
---
# {{.Name}}

{{.Description}}

## Usage
{{ wrapWithBackticks .UseLine }}

## Examples

{{ wrapWithBackticks .Examples }}

{{if .HasFlags}}
## Flags

{{ wrapWithBackticks .Flags }}{{end}}

{{if .HasInheritedFlags}}
## Inherited Flags

{{ wrapWithBackticks .InheritedFlags }}{{end}}

{{ if .AssociatedCommands }}
## Related Commands

%s
{{ end }}
`
)

type page struct {
	Name                string
	HasFlags            bool
	Flags               string
	HasInheritedFlags   bool
	InheritedFlags      string
	Description         string
	AssociatedCommands  []*cobra.Command
	Examples            string
	UseLine             string
	CommandPath         string
	ParentCommandPath   string
	HasRunnableChildren bool
}

// GenerateDocs will generate the documentation
// for all the commands under the ./docs folder.
func GenerateDocs() error {
	return GenMarkdownTree(docsRootCmd(), docsPath)
}

// docsRootCmd builds the full command tree that the docs are generated from.
func docsRootCmd() *cobra.Command {
	baseCmd := &cobra.Command{
		Use:   "auth0",
		Short: rootShort,
	}
	baseCmd.SetUsageTemplate(namespaceUsageTemplate())

	cli := &cli{}
	addPersistentFlags(baseCmd, cli)
	addSubCommands(baseCmd, cli)

	return baseCmd
}

// GenMarkdownTree is the same as GenMarkdownTree, but with linkHandler.
func GenMarkdownTree(cmd *cobra.Command, dir string) error {
	for _, c := range documentedCommands(cmd) {
		if err := GenMarkdownTree(c, dir); err != nil {
			return err
		}
	}

	basename := strings.ReplaceAll(cmd.CommandPath(), " ", "_") + ".md"
	filename := filepath.Join(dir, basename)
	f, err := os.Create(filename)
	if err != nil {
		return err
	}
	defer func() {
		_ = f.Close()
	}()

	isHomepage := cmd.CommandPath() == "auth0"
	if isHomepage {
		return GenerateHomepage(cmd, f)
	}

	isParentPage := !cmd.Runnable()
	if isParentPage {
		return GenerateParentPage(cmd, f)
	}

	return GenerateCommandPage(cmd, f)
}

// documentedCommands returns the subcommands that get a docs page, skipping hidden and deprecated
// ones, so page links only point at pages that exist.
func documentedCommands(cmd *cobra.Command) []*cobra.Command {
	var cmds []*cobra.Command
	for _, c := range cmd.Commands() {
		if c.IsAvailableCommand() && !c.IsAdditionalHelpTopicCommand() {
			cmds = append(cmds, c)
		}
	}
	return cmds
}

// GenerateHomepage creates custom markdown for the homepage.
func GenerateHomepage(cmd *cobra.Command, w io.Writer) error {
	templateBody := fmt.Sprintf(homepageTemplate, associatedCommandsFragment)

	pageData := page{
		CommandPath:        cmd.CommandPath(),
		AssociatedCommands: documentedCommands(cmd),
	}

	return GeneratePage(w, "homepageTemplate", templateBody, pageData)
}

// GenerateParentPage creates custom markdown for the parent command pages.
func GenerateParentPage(cmd *cobra.Command, w io.Writer) error {
	templateBody := fmt.Sprintf(parentPageTemplate, associatedCommandsFragment)

	associatedCommands := documentedCommands(cmd)
	hasRunnableChildren := false
	for _, c := range associatedCommands {
		if c.Runnable() {
			hasRunnableChildren = true
		}
	}

	parentCommand := ""
	if cmd.Parent().Runnable() {
		parentCommand = cmd.Parent().CommandPath()
	}

	pageData := page{
		Name:                cmd.CommandPath(),
		Description:         cmd.Long,
		CommandPath:         cmd.CommandPath(),
		AssociatedCommands:  associatedCommands,
		ParentCommandPath:   parentCommand,
		HasRunnableChildren: hasRunnableChildren,
	}

	return GeneratePage(w, "parentPageTemplate", templateBody, pageData)
}

// GenerateCommandPage creates custom markdown for the individual command pages.
func GenerateCommandPage(cmd *cobra.Command, w io.Writer) error {
	templateBody := fmt.Sprintf(commandPageTemplate, associatedCommandsFragment)

	parentCommand := cmd.Parent()

	associatedCommands := documentedCommands(parentCommand)
	if parentCommand.Name() == "auth0" {
		associatedCommands = nil
	}

	pageData := page{
		Name:               cmd.CommandPath(),
		Description:        cmd.Long,
		HasFlags:           cmd.HasLocalFlags(),
		Flags:              cmd.NonInheritedFlags().FlagUsages(),
		HasInheritedFlags:  cmd.HasInheritedFlags(),
		InheritedFlags:     cmd.InheritedFlags().FlagUsages(),
		CommandPath:        cmd.CommandPath(),
		AssociatedCommands: associatedCommands,
		Examples:           cmd.Example,
		UseLine:            cmd.UseLine(),
		ParentCommandPath:  parentCommand.CommandPath(),
	}

	return GeneratePage(w, "commandPageTemplate", templateBody, pageData)
}

func GeneratePage(w io.Writer, name, body string, data interface{}) error {
	t, err := template.New(name).
		Funcs(template.FuncMap{
			"link": func(commandPath string) string {
				return strings.ReplaceAll(commandPath, " ", "_") + ".md"
			},
			"wrapWithBackticks": func(body string) string {
				body = strings.TrimSuffix(body, "\n")
				return fmt.Sprintf("```\n%s\n```", body)
			},
		}).
		Parse(body)
	if err != nil {
		return err
	}

	var page bytes.Buffer
	if err = t.Execute(&page, data); err != nil {
		return err
	}

	_, err = page.WriteTo(w)
	return err
}
