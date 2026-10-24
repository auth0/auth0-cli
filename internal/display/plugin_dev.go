package display

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/auth0/auth0-cli/internal/plugins"
)

// PluginProblem is one thing wrong with a plugin manifest: the JSON path of the
// field, and what is wrong with it.
type PluginProblem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// PluginValidation is the result of checking a plugin manifest. Problems is empty,
// and not null, when the manifest is valid. Warnings are things that do not make
// the manifest invalid but that a person should fix, and are also empty, and not
// null, when there are none.
type PluginValidation struct {
	Valid    bool            `json:"valid"`
	Problems []PluginProblem `json:"problems"`
	Warnings []string        `json:"warnings"`
}

// PluginLinkResult is the result of linking a local build of a plugin. Banner is
// the line that every run of the linked plugin prints on stderr. ApproveCommand is
// only set when ApprovalRequired is true and there is a tenant.
type PluginLinkResult struct {
	ID               string `json:"id"`
	Version          string `json:"version"`
	Path             string `json:"path"`
	Bin              string `json:"bin"`
	Banner           string `json:"banner"`
	ApprovalRequired bool   `json:"approvalRequired"`
	ApproveCommand   string `json:"approveCommand,omitempty"`

	// ReplacesInstalled is true when an installed plugin has the same name, so that
	// the linked build runs in its place.
	ReplacesInstalled bool `json:"replacesInstalled"`
}

// PluginUnlinkResult is the result of unlinking a plugin.
type PluginUnlinkResult struct {
	ID       string `json:"id"`
	Unlinked bool   `json:"unlinked"`
}

// PluginPolicyGenerated is the result of writing a dev policy: where it is, how
// many rules it has, and the warnings about scopes that allow no call. Warnings is
// empty, and not null, when there are none.
type PluginPolicyGenerated struct {
	Path     string   `json:"path"`
	Rules    int      `json:"rules"`
	Warnings []string `json:"warnings"`
}

// PluginRecord is the catalog version record that a plugin directory produces,
// without the artifacts. The fields are in the order of the registry record, with
// the ID first. The permissions must be as Manifest.Permissions returns them.
type PluginRecord struct {
	ID              string                   `json:"id"`
	Version         string                   `json:"version"`
	Engines         *plugins.Engines         `json:"engines,omitempty"`
	Platforms       []plugins.Platform       `json:"platforms"`
	PermissionsHash string                   `json:"permissionsHash"`
	Permissions     plugins.Permissions      `json:"permissions"`
	Commands        []plugins.ConsentCommand `json:"commands"`
}

// PluginCreateResult is the result of creating a plugin project: the absolute
// directory it was written to, the paths of its files relative to that directory,
// the plugin ID and the language. Warnings holds what the person should know
// about the project, and is left out when there is nothing.
type PluginCreateResult struct {
	Dir      string   `json:"dir"`
	Files    []string `json:"files"`
	ID       string   `json:"id"`
	Lang     string   `json:"lang"`
	Warnings []string `json:"warnings,omitempty"`
}

type pluginProblemView struct {
	PluginProblem
}

func (v *pluginProblemView) AsTableHeader() []string {
	return []string{"Path", "Problem"}
}

func (v *pluginProblemView) AsTableRow() []string {
	return []string{plugins.SafeText(v.Path), plugins.SafeText(v.Message)}
}

func (v *pluginProblemView) Object() any {
	return &v.PluginProblem
}

// PluginValidation prints the result of checking a manifest. A person gets a
// table of the problems, or a line when there are none, and JSON gets the result
// with the warnings. A person is not shown the warnings here, because the command
// has already warned them on stderr.
func (r *Renderer) PluginValidation(result PluginValidation) {
	if result.Warnings == nil {
		result.Warnings = []string{}
	}

	switch {
	case r.Format == OutputFormatJSON:
		r.JSONResult(result)
	case r.Format == OutputFormatJSONCompact:
		r.JSONCompactResult(result)
	case result.Valid:
		r.Infof("The plugin manifest is valid.")
	default:
		problems := make([]View, 0, len(result.Problems))
		for _, problem := range result.Problems {
			problems = append(problems, &pluginProblemView{problem})
		}

		r.Results(problems)
	}
}

// PluginLinked prints the result of linking a plugin as JSON. In the other formats
// it prints nothing, because the command already told the person what it did.
func (r *Renderer) PluginLinked(result PluginLinkResult) {
	switch r.Format {
	case OutputFormatJSON:
		r.JSONResult(result)
	case OutputFormatJSONCompact:
		r.JSONCompactResult(result)
	}
}

// PluginUnlinked prints the result of unlinking a plugin as JSON. In the other
// formats it prints nothing, because the command already told the person what it
// did.
func (r *Renderer) PluginUnlinked(result PluginUnlinkResult) {
	switch r.Format {
	case OutputFormatJSON:
		r.JSONResult(result)
	case OutputFormatJSONCompact:
		r.JSONCompactResult(result)
	}
}

// PluginPolicyGenerated prints the result of writing a dev policy as JSON. In the
// other formats it prints nothing, because the command already told the person
// what it did.
func (r *Renderer) PluginPolicyGenerated(result PluginPolicyGenerated) {
	if result.Warnings == nil {
		result.Warnings = []string{}
	}

	switch r.Format {
	case OutputFormatJSON:
		r.JSONResult(result)
	case OutputFormatJSONCompact:
		r.JSONCompactResult(result)
	}
}

// PluginRecord prints a version record as one JSON document, in every format: the
// command is made to be piped into a file, so the document has two-space
// indentation, no colors, no escaping of <, > and &, and always ends with a newline.
func (r *Renderer) PluginRecord(record PluginRecord) {
	var out bytes.Buffer

	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")

	if err := encoder.Encode(record); err != nil {
		r.Errorf("couldn't marshal the record as JSON: %v", err)
		return
	}

	r.OutputPreformattedJSON(strings.TrimSuffix(out.String(), "\n"))
}

// PluginCreated prints the result of creating a plugin project as JSON. In the
// other formats it prints nothing, because the command already told the person
// what it did and what to do next.
func (r *Renderer) PluginCreated(result PluginCreateResult) {
	switch r.Format {
	case OutputFormatJSON:
		r.JSONResult(result)
	case OutputFormatJSONCompact:
		r.JSONCompactResult(result)
	}
}
