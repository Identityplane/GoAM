package integration

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/Identityplane/GoAM/test/integration"
	"github.com/stretchr/testify/require"
)

func TestAuthorizationRequest(t *testing.T) {
	e := integration.SetupIntegrationTest(t, "")
	const endpoint = "/acme/customers/oauth2/authorize"
	const callback = "http://localhost:3000"

	t.Run("POST uses form fields including flow and state", func(t *testing.T) {
		const state = "form + value & more"
		resp := e.POST(endpoint).
			WithQuery("state", "ignored").
			WithFormField("client_id", "backend-api").
			WithFormField("redirect_uri", callback).
			WithFormField("response_type", "code").
			WithFormField("scope", "openid write:flows").
			WithFormField("flow", "mock_success").
			WithFormField("state", state).
			Expect().Status(http.StatusSeeOther)

		location, err := url.Parse(resp.Header("Location").Raw())
		require.NoError(t, err)
		require.Equal(t, callback, location.Scheme+"://"+location.Host+location.Path)
		require.Equal(t, state, location.Query().Get("state"))
		require.NotEmpty(t, location.Query().Get("code"))
	})

	t.Run("GET rejects an unregistered callback suffix locally", func(t *testing.T) {
		resp := e.GET(endpoint).
			WithQuery("client_id", "backend-api").
			WithQuery("redirect_uri", callback+"/extra").
			WithQuery("response_type", "code").
			WithQuery("scope", "openid").
			Expect().Status(http.StatusBadRequest)
		resp.Header("Location").IsEmpty()
		resp.JSON().Object().Value("error").IsEqual("invalid_request")
	})

	t.Run("POST does not use a callback from the query", func(t *testing.T) {
		resp := e.POST(endpoint).
			WithQuery("redirect_uri", callback).
			WithFormField("client_id", "backend-api").
			WithFormField("response_type", "code").
			WithFormField("scope", "openid").
			Expect().Status(http.StatusBadRequest)
		resp.Header("Location").IsEmpty()
		resp.JSON().Object().Value("error").IsEqual("invalid_request")
	})
}
