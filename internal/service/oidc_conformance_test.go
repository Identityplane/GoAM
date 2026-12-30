package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Identityplane/GoAM/internal/config"
	"github.com/Identityplane/GoAM/internal/db/sqlite_adapter"
	"github.com/Identityplane/GoAM/internal/lib/oauth2"
	"github.com/Identityplane/GoAM/pkg/model"
	"github.com/Identityplane/GoAM/pkg/server_settings"
	services_interface "github.com/Identityplane/GoAM/pkg/services"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/stretchr/testify/require"
)

func TestOIDCCodeBinding(t *testing.T) {
	verifier := strings.Repeat("x", 43)
	challenge, err := oauth2.GenerateCodeChallenge(verifier)
	require.NoError(t, err)
	original := &model.AuthorizeRequest{RedirectURI: "https://client.example/cb?a=1"}
	source := &model.ClientSession{CodeChallenge: challenge, CodeChallengeMethod: "S256"}
	req := &oauth2.Oauth2TokenRequest{RedirectURI: original.RedirectURI, CodeVerifier: verifier}
	for _, confidential := range []bool{true, false} {
		require.Nil(t, validateCodeBinding(req, source, original, confidential))
		for _, invalid := range []string{"", strings.Repeat("y", 43), "short"} {
			bad := *req
			bad.CodeVerifier = invalid
			require.Equal(t, "invalid_grant", validateCodeBinding(&bad, source, original, confidential).Error)
		}
		for _, uri := range []string{"", original.RedirectURI + "2"} {
			bad := *req
			bad.RedirectURI = uri
			require.NotNil(t, validateCodeBinding(&bad, source, original, confidential))
		}
		require.NotNil(t, validateCodeBinding(req, &model.ClientSession{}, original, confidential))
	}
}

func TestOIDCIndividualClaims(t *testing.T) {
	user := model.User{ID: "u", UserAttributes: []*model.UserAttribute{
		{Type: model.AttributeTypeUsername, Value: &model.UsernameAttributeValue{Name: "Alex", UpdatedAt: "2026-01-01T00:00:00Z"}},
		{Type: model.AttributeTypePhone, Value: &model.PhoneAttributeValue{Phone: "+12025550123", Verified: true}},
		{Type: model.AttributeTypeAddress, Value: &model.AddressAttributeValue{Country: "US"}},
	}}
	svc := NewUserClaimsService()
	granted, err := svc.GetUserClaims(user, "openid", nil)
	require.NoError(t, err)
	require.Equal(t, map[string]any{"sub": "u"}, granted)
	available, err := svc.GetUserClaims(user, "openid profile phone address", nil)
	require.NoError(t, err)
	require.Equal(t, int64(1767225600), available["updated_at"])
	require.Equal(t, true, available["phone_number_verified"])
	require.Equal(t, "US", available["address"].(*model.AddressAttributeValue).Country)
	app := &model.Application{Settings: &model.ApplicationExtensionSettings{OAuth2Settings: &model.OAuth2Settings{AllowedClaims: []string{"name"}}}}
	wanted := map[string]*model.ClaimRequest{"name": {Essential: true, Values: []any{"Alex", "Sam"}}, "phone_number": nil}
	require.Equal(t, map[string]any{"name": "Alex"}, selectClaims(wanted, granted, available, app))
	app.ConsentRequired = true
	require.Empty(t, selectClaims(wanted, granted, available, app))
	wanted["name"] = &model.ClaimRequest{Value: "Sam"}
	require.Equal(t, map[string]any{"phone_number": "+12025550123"}, selectClaims(wanted, available, available, app))
}

func TestIDTokenSigningAndRotation(t *testing.T) {
	db, err := sqlite_adapter.Init(sqlite_adapter.Config{Driver: "sqlite", DSN: ":memory:"})
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	require.NoError(t, sqlite_adapter.RunMigrations(db))
	require.NoError(t, sqlite_adapter.RunMigrations(db))
	store, err := sqlite_adapter.NewSigningKeyDB(db)
	require.NoError(t, err)
	svc := NewJWTService(store)
	issued := map[string]string{}
	for _, alg := range []string{"", "ES256"} {
		raw, err := svc.SignIDToken("t", "r", alg, map[string]any{"sub": "alex"})
		require.NoError(t, err)
		issued[signingAlgorithm(alg)] = raw
	}
	_, err = svc.SignIDToken("t", "r", "none", nil)
	require.Error(t, err)
	require.NoError(t, svc.RotateKey("t", "r"))
	rawKeys, err := svc.LoadPublicKeys("t", "r")
	require.NoError(t, err)
	var set jose.JSONWebKeySet
	require.NoError(t, json.Unmarshal([]byte(rawKeys), &set))
	require.Len(t, set.Keys, 4)
	for _, key := range set.Keys {
		require.True(t, key.IsPublic())
	}
	for alg, raw := range issued {
		token, err := jwt.ParseSigned(raw, []jose.SignatureAlgorithm{jose.SignatureAlgorithm(alg)})
		require.NoError(t, err)
		var claims jwt.Claims
		require.NoError(t, token.Claims(set, &claims))
		require.Equal(t, "alex", claims.Subject)
		next, err := svc.SignIDToken("t", "r", alg, map[string]any{"sub": "alex"})
		require.NoError(t, err)
		rotated, err := jwt.ParseSigned(next, []jose.SignatureAlgorithm{jose.SignatureAlgorithm(alg)})
		require.NoError(t, err)
		require.NotEqual(t, token.Headers[0].KeyID, rotated.Headers[0].KeyID)
	}
}

func TestSharedCallbackRequiresResponseIssuer(t *testing.T) {
	previous := config.ServerSettings
	config.ServerSettings = &server_settings.GoamServerSettings{}
	t.Cleanup(func() { config.ServerSettings = previous })
	realm := &services_interface.LoadedRealm{Config: &model.Realm{}}
	first := &model.GraphNode{Use: "genericOIDCLogin", ConfigPrefix: "main_", CustomConfig: map[string]string{"main_issuer": "https://one.example"}}
	second := &model.GraphNode{Use: "genericOIDCLogin", ConfigPrefix: "second_", CustomConfig: map[string]string{"second_issuer": "https://two.example"}}
	flow := &model.FlowDefinition{Nodes: map[string]*model.GraphNode{"first": first}}
	overwriteNodeSettings(flow, realm)
	require.Empty(t, first.CustomConfig["require_response_issuer"])
	flow.Nodes["second"] = second
	overwriteNodeSettings(flow, realm)
	for _, node := range flow.Nodes {
		require.Equal(t, "true", node.CustomConfig["require_response_issuer"])
	}
}
