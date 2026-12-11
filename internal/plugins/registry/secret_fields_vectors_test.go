package registry_test

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/plugins/registry"
)

// secretFieldsVector is one section of the secret fields contract vectors. A
// vector holds the section either as a JSON value or as raw text, for a problem
// that cannot be written as a JSON value, such as a repeated key.
type secretFieldsVector struct {
	Name         string          `json:"name"`
	Reason       string          `json:"reason"`
	Names        string          `json:"names"`
	NamesGo      string          `json:"namesGo"`
	NamesSchema  string          `json:"namesSchema"`
	SecretFields json.RawMessage `json:"secretFields"`
	Raw          string          `json:"raw"`
}

// section returns the text of the section.
func (v secretFieldsVector) section() []byte {
	if v.Raw != "" {
		return []byte(v.Raw)
	}

	return v.SecretFields
}

// wantedGo returns what the error of the check on the section alone must say.
func (v secretFieldsVector) wantedGo() string {
	if v.NamesGo != "" {
		return v.NamesGo
	}

	return v.Names
}

// wantedSchema returns what the error of ParseIndex must say.
func (v secretFieldsVector) wantedSchema() string {
	if v.NamesSchema != "" {
		return v.NamesSchema
	}

	return v.Names
}

// indexWithSecretFields returns the minimal index of the index contract vectors
// with the section added. The section is written as it is, so a repeated key
// reaches the parser.
func indexWithSecretFields(t *testing.T, minimal []byte, section []byte) []byte {
	t.Helper()

	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(minimal, &fields))

	delete(fields, "secretFields")

	head, err := json.Marshal(fields)
	require.NoError(t, err)

	// Replace the closing brace of the document with the section.
	data := bytes.TrimSuffix(head, []byte("}"))
	data = append(data, []byte(`,"secretFields":`)...)
	data = append(data, section...)

	return append(data, '}')
}

// checkSecretFields decodes the section strictly and validates it, which is the
// check on the section alone.
func checkSecretFields(section []byte) error {
	var fields registry.SecretFields

	decoder := json.NewDecoder(bytes.NewReader(section))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&fields); err != nil {
		return err
	}

	return fields.Validate()
}

func TestSecretFields_ContractVectors(t *testing.T) {
	content, err := os.ReadFile("testdata/secret-fields-contract-vectors.json")
	require.NoError(t, err)

	var vectors struct {
		Valid   []secretFieldsVector `json:"valid"`
		Invalid []secretFieldsVector `json:"invalid"`
	}
	require.NoError(t, json.Unmarshal(content, &vectors))
	require.NotEmpty(t, vectors.Valid)
	require.NotEmpty(t, vectors.Invalid)

	indexContent, err := os.ReadFile("testdata/index-contract-vectors.json")
	require.NoError(t, err)

	var indexVectors struct {
		Valid []contractVector `json:"valid"`
	}
	require.NoError(t, json.Unmarshal(indexContent, &indexVectors))
	require.NotEmpty(t, indexVectors.Valid)

	minimal := indexVectors.Valid[0].data()

	// The index without the section must be valid, so that a failure is the
	// failure of the section.
	_, err = registry.ParseIndex(minimal)
	require.NoError(t, err)

	for _, vector := range vectors.Valid {
		t.Run("accepts "+vector.Name, func(t *testing.T) {
			require.NotEmpty(t, vector.SecretFields)
			require.Empty(t, vector.Raw)

			assert.NoError(t, checkSecretFields(vector.section()), "the check on the section alone")

			index, err := registry.ParseIndex(indexWithSecretFields(t, minimal, vector.section()))
			require.NoError(t, err, "the check as part of an index")
			assert.NotZero(t, index.SecretFields.FormatVersion)
		})
	}

	for _, vector := range vectors.Invalid {
		t.Run("rejects "+vector.Name, func(t *testing.T) {
			require.NotEmpty(t, vector.Reason)
			require.NotEmpty(t, vector.wantedGo(), "the text the check on the section alone must print")
			require.NotEmpty(t, vector.wantedSchema(), "the text the check on an index must print")
			require.NotEqual(t, len(vector.SecretFields) == 0, vector.Raw == "", "a vector holds a section or raw text")

			// The check on the section alone cannot see the problems of the text of a
			// section, such as a repeated key, so raw vectors only go through the
			// parser of the index.
			if vector.Raw == "" {
				err := checkSecretFields(vector.section())
				require.Error(t, err, "the check on the section alone")
				assert.Contains(t, err.Error(), vector.wantedGo())
			}

			index, err := registry.ParseIndex(indexWithSecretFields(t, minimal, vector.section()))

			assert.Nil(t, index)
			require.ErrorIs(t, err, registry.ErrInvalidIndex, "the check as part of an index")
			assert.Contains(t, err.Error(), vector.wantedSchema())
		})
	}
}

func TestSecretFields_ContractMatchVectors(t *testing.T) {
	content, err := os.ReadFile("testdata/secret-fields-contract-vectors.json")
	require.NoError(t, err)

	var vectors struct {
		Match []struct {
			Name    string   `json:"name"`
			Pattern string   `json:"pattern"`
			Path    []string `json:"path"`
			Matches bool     `json:"matches"`
		} `json:"match"`
	}
	require.NoError(t, json.Unmarshal(content, &vectors))
	require.NotEmpty(t, vectors.Match)

	var matching, notMatching int

	for _, vector := range vectors.Match {
		if vector.Matches {
			matching++
		} else {
			notMatching++
		}

		t.Run(vector.Name, func(t *testing.T) {
			require.NotEmpty(t, vector.Pattern)

			pattern, err := registry.ParseSecretPath(vector.Pattern)
			require.NoError(t, err)

			assert.Equal(t, vector.Matches, registry.MatchSecretPath(pattern, vector.Path))
		})
	}

	assert.NotZero(t, matching, "vectors that match")
	assert.NotZero(t, notMatching, "vectors that do not match")
}
