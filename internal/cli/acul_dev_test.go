package cli

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/auth0/go-auth0/management"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/auth0/auth0-cli/internal/auth0"
	"github.com/auth0/auth0-cli/internal/auth0/mock"
)

type renderingRestoreClient struct {
	rawHTTPClientStub
	gotMethod  string
	gotURI     string
	gotPayload interface{}
	calls      int
}

func (c *renderingRestoreClient) Request(_ context.Context, method, uri string, payload interface{}, _ ...management.RequestOption) error {
	c.gotMethod, c.gotURI, c.gotPayload = method, uri, payload
	c.calls++
	return nil
}

func TestRestoreOriginalRenderings(t *testing.T) {
	tests := []struct {
		name     string
		original *management.PromptRendering
		expected string
	}{
		{
			name:     "unconfigured screen restores to standard with head tags cleared",
			original: &management.PromptRendering{},
			expected: `{"configs":[{"prompt":"login-id","screen":"login-id","rendering_mode":"standard","head_tags":[]}]}`,
		},
		{
			name: "configured screen restores all saved settings",
			original: &management.PromptRendering{
				RenderingMode:           &management.RenderingModeAdvanced,
				HeadTags:                []interface{}{map[string]interface{}{"tag": "script"}},
				ContextConfiguration:    &[]string{"branding.settings"},
				DefaultHeadTagsDisabled: auth0.Bool(true),
				UsePageTemplate:         auth0.Bool(false),
			},
			expected: `{"configs":[{"prompt":"login-id","screen":"login-id","rendering_mode":"advanced",
				"head_tags":[{"tag":"script"}],"context_configuration":["branding.settings"],
				"default_head_tags_disabled":true,"use_page_template":false}]}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := &renderingRestoreClient{}
			cli := &cli{api: &auth0.API{HTTPClient: client}}

			err := restoreOriginalRenderings(context.Background(), cli, map[string]*management.PromptRendering{"login-id": test.original})
			require.NoError(t, err)

			got, err := json.Marshal(client.gotPayload)
			require.NoError(t, err)
			assert.Equal(t, "PATCH", client.gotMethod)
			assert.Equal(t, "https://example.test/api/v2/prompts/rendering", client.gotURI)
			assert.JSONEq(t, test.expected, string(got))
		})
	}
}

func TestRestoreOriginalRenderingsChunksAt20(t *testing.T) {
	originals := make(map[string]*management.PromptRendering)
	for screen := range ScreenPromptMap {
		if len(originals) == 21 {
			break
		}
		originals[screen] = &management.PromptRendering{}
	}

	client := &renderingRestoreClient{}
	err := restoreOriginalRenderings(context.Background(), &cli{api: &auth0.API{HTTPClient: client}}, originals)
	require.NoError(t, err)
	assert.Equal(t, 2, client.calls)
}

func TestFetchOriginalRenderingsTreatsNilAsUnconfigured(t *testing.T) {
	ctrl := gomock.NewController(t)
	promptAPI := mock.NewMockPromptAPI(ctrl)
	promptAPI.EXPECT().
		ReadRendering(gomock.Any(), management.PromptType("login-id"), management.ScreenName("login-id")).
		Return(nil, nil)

	originals, err := fetchOriginalRenderings(context.Background(), &cli{api: &auth0.API{Prompt: promptAPI}}, []string{"login-id"})
	require.NoError(t, err)
	assert.Equal(t, &management.PromptRendering{}, originals["login-id"])
}
