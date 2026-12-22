package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/auth0/go-auth0/management"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/auth0/auth0-cli/internal/auth0"
	"github.com/auth0/auth0-cli/internal/display"
)

// newPaginatedTokenExchangeAPI serves two profiles over two checkpoint pages.
func newPaginatedTokenExchangeAPI(t *testing.T) auth0.TokenExchangeAPI {
	t.Helper()

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.URL.Query().Get("from") == "checkpoint-2" {
			_, _ = w.Write([]byte(`{"token_exchange_profiles":[{"id":"tep_2","name":"profile-2"}]}`))
			return
		}

		_, _ = w.Write([]byte(`{"token_exchange_profiles":[{"id":"tep_1","name":"profile-1"}],"next":"checkpoint-2"}`))
	}))
	t.Cleanup(server.Close)

	client, err := management.New(
		strings.TrimPrefix(server.URL, "https://"),
		management.WithStaticToken("test-token"),
		management.WithClient(server.Client()),
	)
	require.NoError(t, err)

	return client.TokenExchangeProfile
}

func TestListTokenExchangeProfilesCmd(t *testing.T) {
	t.Run("it lists profiles from every page", func(t *testing.T) {
		stdout := &bytes.Buffer{}
		cli := &cli{
			renderer: &display.Renderer{
				MessageWriter: io.Discard,
				ResultWriter:  stdout,
			},
			api: &auth0.API{TokenExchange: newPaginatedTokenExchangeAPI(t)},
		}

		cmd := listTokenExchangeProfilesCmd(cli)
		cmd.SetArgs([]string{})

		require.NoError(t, cmd.Execute())
		assert.Contains(t, stdout.String(), "profile-1")
		assert.Contains(t, stdout.String(), "profile-2")
	})
}

func TestTokenExchangeProfilePickerOptions(t *testing.T) {
	t.Run("it offers profiles from every page", func(t *testing.T) {
		cli := &cli{api: &auth0.API{TokenExchange: newPaginatedTokenExchangeAPI(t)}}

		opts, err := cli.tokenExchangeProfilePickerOptions(context.Background())

		require.NoError(t, err)
		require.Len(t, opts, 2)
		assert.Equal(t, "tep_1", opts[0].value)
		assert.Equal(t, "tep_2", opts[1].value)
	})
}
