package proxy

import (
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestProxy_PassesOnARateLimitAndNeverRetriesIt(t *testing.T) {
	const body = `{"statusCode":429,"error":"Too Many Requests","message":"Global limit has been reached"}`

	rateLimited := map[string]string{
		"Retry-After":           "7",
		"X-RateLimit-Limit":     "50",
		"X-RateLimit-Remaining": "0",
		"X-RateLimit-Reset":     "1700000000",
	}

	e := startProxy(t, []string{"read:clients"}, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		for name, value := range rateLimited {
			w.Header().Set(name, value)
		}

		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, body)
	})

	for call := 1; call <= 2; call++ {
		resp, content := e.do(http.MethodGet, "/api/v2/clients", nil)

		assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode, "call %d", call)
		assert.Equal(t, body, string(content), "call %d", call)

		for name, want := range rateLimited {
			assert.Equal(t, []string{want}, resp.Header.Values(name), "call %d: %s", call, name)
		}

		assert.Len(t, e.upstream.requests(), call, "the tenant is asked once for every call of the plugin, so a 429 is never retried")
	}

	assert.Zero(t, e.tokens.refreshCount(), "a 429 is not a rejected token")
}
