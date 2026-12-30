package integration

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/Identityplane/GoAM/test/integration"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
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

func TestOIDCRequestErrors(t *testing.T) {
	e := integration.SetupIntegrationTest(t, "")
	const prefix = "/acme/customers/oauth2/"
	const issuer = "http://localhost:8080/acme/customers"
	for _, tc := range []struct{ name, value, want string }{
		{"response_type", "", "invalid_request"},
		{"request_uri", "https://client.example/request", "request_uri_not_supported"},
		{"prompt", "none login", "invalid_request"},
		{"claims", "name email", "invalid_request"},
		{"max_age", "-1", "invalid_request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := e.GET(prefix+"authorize").WithQuery("client_id", "backend-api").
				WithQuery("redirect_uri", "http://localhost:3000").WithQuery("scope", "openid").
				WithQuery("state", "state").WithQuery("flow", "mock_success")
			if tc.name != "response_type" {
				req.WithQuery("response_type", "code").WithQuery(tc.name, tc.value)
			}
			r := req.Expect().Status(http.StatusSeeOther)
			location, err := url.Parse(r.Header("Location").Raw())
			require.NoError(t, err)
			require.Equal(t, tc.want, location.Query().Get("error"))
			require.Equal(t, "state", location.Query().Get("state"))
			require.Equal(t, issuer, location.Query().Get("iss"))
		})
	}
	t.Run("basic authentication challenge", func(t *testing.T) {
		resp := e.POST(prefix+"token").WithBasicAuth("backend-api", "incorrect").
			WithFormField("grant_type", "client_credentials").Expect().Status(http.StatusUnauthorized)
		resp.Header("WWW-Authenticate").Contains("Basic")
		resp.JSON().Object().HasValue("error", "invalid_client")
	})
	t.Run("duplicate form parameter", func(t *testing.T) {
		e.POST(prefix+"token").WithHeader("Content-Type", "application/x-www-form-urlencoded").
			WithBytes([]byte("grant_type=refresh_token&grant_type=client_credentials")).
			Expect().Status(http.StatusBadRequest).JSON().Object().HasValue("error", "invalid_request")
	})
	for _, tc := range []struct{ grant, want string }{
		{"unknown", "unsupported_grant_type"}, {"refresh_token", "invalid_grant"},
	} {
		t.Run(tc.grant, func(t *testing.T) {
			e.POST(prefix+"token").WithBasicAuth("backend-api", "backend-api-secret").
				WithFormField("grant_type", tc.grant).WithFormField("refresh_token", "expired").
				Expect().Status(http.StatusBadRequest).JSON().Object().HasValue("error", tc.want)
		})
	}
}

func TestConfidentialCodeExchange(t *testing.T) {
	e := integration.SetupIntegrationTest(t, "")
	const prefix = "/acme/customers/oauth2/"
	const callback = "http://localhost:3000"
	verifier := oauth2.GenerateVerifier()
	location := e.GET(prefix+"authorize").WithQuery("client_id", "backend-api").
		WithQuery("redirect_uri", callback).WithQuery("scope", "write:flows").
		WithQuery("flow", "mock_success").WithQuery("response_type", "code").
		WithQuery("code_challenge_method", "S256").WithQuery("code_challenge", oauth2.S256ChallengeFromVerifier(verifier)).
		Expect().Status(http.StatusSeeOther).Header("Location").Raw()
	u, err := url.Parse(location)
	require.NoError(t, err)
	code := u.Query().Get("code")
	require.NotEmpty(t, code)
	exchange := func(uri, v string, status int) map[string]any {
		return e.POST(prefix+"token").WithBasicAuth("backend-api", "backend-api-secret").
			WithFormField("code", code).WithFormField("grant_type", "authorization_code").
			WithFormField("redirect_uri", uri).WithFormField("code_verifier", v).
			Expect().Status(status).JSON().Object().Raw()
	}
	require.Equal(t, "invalid_grant", exchange(callback+"/other", verifier, 400)["error"])
	require.Equal(t, "invalid_grant", exchange(callback, oauth2.GenerateVerifier(), 400)["error"])
	result := exchange(callback, verifier, 200)
	require.NotContains(t, result, "id_token")
	require.NotEmpty(t, result["access_token"])
	require.NotEmpty(t, result["refresh_token"])
	require.Equal(t, "invalid_grant", exchange(callback, verifier, 400)["error"])
	e.GET(prefix+"userinfo").WithHeader("Authorization", "Bearer "+result["access_token"].(string)).
		Expect().Status(http.StatusUnauthorized).Header("WWW-Authenticate").Contains("invalid_token")
	e.POST(prefix+"token").WithBasicAuth("backend-api", "backend-api-secret").
		WithFormField("grant_type", "refresh_token").WithFormField("refresh_token", result["refresh_token"]).
		Expect().Status(http.StatusBadRequest).JSON().Object().HasValue("error", "invalid_grant")
}
