package node_oidc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Identityplane/GoAM/pkg/model"
	"github.com/go-jose/go-jose/v4"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

type loginUsers struct {
	model.UserRepository
	lookup string
}

func (u *loginUsers) GetByAttributeIndex(_ context.Context, _, index string) (*model.User, error) {
	u.lookup = index
	return nil, nil
}

func (*loginUsers) NewUserModel(_ *model.AuthenticationSession) (*model.User, error) {
	return &model.User{ID: "local-user"}, nil
}

func signIDToken(t *testing.T, key *ecdsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key}, nil)
	require.NoError(t, err)
	data, err := json.Marshal(claims)
	require.NoError(t, err)
	signed, err := signer.Sign(data)
	require.NoError(t, err)
	raw, err := signed.CompactSerialize()
	require.NoError(t, err)
	return raw
}

// Exercise discovery, code exchange, JWKS verification, UserInfo and account
// lookup together. A rejected ID token must stop before either downstream call.
func TestFederatedLogin(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	otherKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	for _, tc := range []struct {
		name   string
		accept bool
	}{
		{"valid", true},
		{"single audience array", true},
		{"trusted additional audience", true},
		{"within configured skew", true},
		{"missing ID token", false},
		{"unsigned", false},
		{"unknown signature", false},
		{"wrong issuer", false},
		{"missing subject", false},
		{"empty subject", false},
		{"wrong audience", false},
		{"untrusted additional audience", false},
		{"missing authorized party", false},
		{"wrong authorized party", false},
		{"missing issuance time", false},
		{"future issuance time", false},
		{"invalid skew", false},
		{"missing expiry", false},
		{"expired", false},
		{"not yet valid", false},
		{"missing nonce", false},
		{"wrong nonce", false},
		{"wrong access token hash", false},
		{"wrong UserInfo subject", false},
		{"missing UserInfo subject", false},
		{"wrong state", false},
		{"wrong response issuer", false},
		{"missing response issuer", false},
		{"empty state", false},
		{"provider error", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			server := httptest.NewServer(mux)
			t.Cleanup(server.Close)
			issuer := server.URL
			mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
				json.NewEncoder(w).Encode(map[string]any{
					"authorization_response_iss_parameter_supported": true, "issuer": issuer, "authorization_endpoint": issuer + "/authorize",
					"token_endpoint": issuer + "/token", "userinfo_endpoint": issuer + "/userinfo",
					"jwks_uri": issuer + "/keys", "id_token_signing_alg_values_supported": []string{"ES256", "none"},
				})
			})
			mux.HandleFunc("/keys", func(w http.ResponseWriter, r *http.Request) {
				// Real providers can publish unsupported keys alongside usable ones.
				json.NewEncoder(w).Encode(map[string]any{"keys": []any{
					map[string]string{"kty": "unknown", "kid": "other"},
					map[string]string{"kty": "EC", "crv": "unsupported"},
					jose.JSONWebKey{Key: &key.PublicKey},
				}})
			})

			cfg := map[string]string{
				CONFIG_ISSUER: issuer, CONFIG_CLIENT_ID: "rp", CONFIG_CLIENT_SECRET: "test-only",
				CONFIG_SCOPE: "email", CONFIG_REDIRECT_URI: "https://rp.example/callback",
			}
			node := &model.GraphNode{CustomConfig: cfg}
			state := &model.AuthenticationSession{}
			users := &loginUsers{}
			run := func(input map[string]string) *model.NodeResult {
				result, err := RunGenericOIDCLoginNode(state, node, input, &model.Repositories{UserRepo: users})
				require.NoError(t, err)
				return result
			}
			prompt := run(nil)
			require.Equal(t, prompt, run(nil))
			auth, err := url.Parse(prompt.Prompts["__redirect"])
			require.NoError(t, err)
			query := auth.Query()
			require.NotEmpty(t, query.Get("state"))
			require.NotEmpty(t, query.Get("nonce"))
			require.NotEqual(t, query.Get("state"), query.Get("nonce"))

			require.Equal(t, "openid email", query.Get("scope"))
			require.Equal(t, "S256", query.Get("code_challenge_method"))
			callback := map[string]string{"iss": issuer, "code": "test-code", "state": query.Get("state")}
			now := time.Now().Unix()
			claims := map[string]any{
				"iss": issuer, "sub": "subject", "aud": "rp", "iat": now, "exp": now + 600, "nonce": query.Get("nonce"),
			}
			info := map[string]string{"sub": "subject"}
			signingKey := key
			switch tc.name {
			case "single audience array":
				claims["aud"] = []string{"rp"}
			case "trusted additional audience", "untrusted additional audience", "missing authorized party":
				claims["aud"] = []string{"other", "rp"}
				if tc.name != "untrusted additional audience" {
					cfg[CONFIG_TRUSTED_AUDIENCES] = "other"
				}
				if tc.name != "missing authorized party" {
					claims["azp"] = "rp"
				}
			case "wrong authorized party":
				claims["azp"] = "other"
			case "unknown signature":
				signingKey = otherKey
			case "wrong issuer":
				claims["iss"] = issuer + "/other"
			case "missing subject":
				delete(claims, "sub")
			case "empty subject":
				claims["sub"] = ""
			case "wrong audience":
				claims["aud"] = "other"
			case "missing issuance time":
				delete(claims, "iat")
			case "within configured skew":
				cfg[CONFIG_CLOCK_SKEW] = "120"
				claims["iat"] = now + 90
			case "future issuance time":
				claims["iat"] = now + 90
			case "invalid skew":
				cfg[CONFIG_CLOCK_SKEW] = "301"
			case "missing expiry":
				delete(claims, "exp")
			case "expired":
				claims["iat"], claims["exp"] = now-600, now-1
			case "not yet valid":
				claims["nbf"] = now + 90
			case "missing nonce":
				delete(claims, "nonce")
			case "wrong nonce":
				claims["nonce"] = "other"
			case "wrong access token hash":
				claims["at_hash"] = "other"
			case "wrong UserInfo subject":
				info["sub"] = "other"
			case "missing UserInfo subject":
				delete(info, "sub")
			case "wrong response issuer":
				callback["iss"] = "https://other.example"
			case "missing response issuer":
				delete(callback, "iss")
			case "wrong state":
				callback["state"] = "other"
			case "empty state":
				delete(state.Context, "oidc_state")
				delete(callback, "state")
			case "provider error":
				callback["error"] = "access_denied"
			}

			response := map[string]string{"token_type": "Bearer", "access_token": "test-access"}
			switch tc.name {
			case "missing ID token":
			case "unsigned":
				payload, err := json.Marshal(claims)
				require.NoError(t, err)
				encode := base64.RawURLEncoding.EncodeToString
				response["id_token"] = encode([]byte(`{"alg":"none"}`)) + "." + encode(payload) + "."
			default:
				response["id_token"] = signIDToken(t, signingKey, claims)
			}
			var exchanges, lookups atomic.Int32
			mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
				if v := r.FormValue("code_verifier"); v == "" || oauth2.S256ChallengeFromVerifier(v) != query.Get("code_challenge") {
					t.Error("invalid PKCE binding")
				}
				exchanges.Add(1)
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(response)
			})
			mux.HandleFunc("/userinfo", func(w http.ResponseWriter, r *http.Request) {
				lookups.Add(1)
				json.NewEncoder(w).Encode(info)
			})
			result := run(callback)
			require.Empty(t, state.Context["oidc_nonce"])
			require.Empty(t, state.Context["oidc_state"])
			if tc.accept {
				require.Equal(t, CONDITION_OIDC_NEW_USER, result.Condition, state.Context["oidc_error"])
				require.Equal(t, issuer+"/subject", users.lookup)
				require.NotNil(t, state.User)
				require.Equal(t, CONDITION_OIDC_FAILURE, run(callback).Condition)
			} else {
				require.Equal(t, CONDITION_OIDC_FAILURE, result.Condition)
				require.Empty(t, users.lookup)
				require.Nil(t, state.User)
			}
			if tc.name == "wrong response issuer" || tc.name == "missing response issuer" || tc.name == "wrong state" || tc.name == "empty state" || tc.name == "provider error" {
				require.Zero(t, exchanges.Load())
			} else {
				require.EqualValues(t, 1, exchanges.Load())
			}
			if tc.accept || tc.name == "wrong UserInfo subject" || tc.name == "missing UserInfo subject" {
				require.EqualValues(t, 1, lookups.Load())
			} else {
				require.Zero(t, lookups.Load())
			}
		})
	}
}
