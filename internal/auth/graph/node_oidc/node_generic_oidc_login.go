package node_oidc

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Identityplane/GoAM/internal/lib"
	"github.com/Identityplane/GoAM/pkg/model"
	"github.com/Identityplane/GoAM/pkg/model/attributes"
	oidc "github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const (
	CONFIG_ISSUER            = "issuer"
	CONFIG_CLIENT_ID         = "client_id"
	CONFIG_CLIENT_SECRET     = "client_secret"
	CONFIG_REDIRECT_URI      = "redirect_uri"
	CONFIG_SCOPE             = "scope"
	CONFIG_CLAIMS            = "claims"
	CONFIG_CLOCK_SKEW        = "clock_skew_seconds"
	CONFIG_TRUSTED_AUDIENCES = "trusted_audiences"

	CONDITION_OIDC_FAILURE       = "oidc_failure"
	CONDITION_OIDC_NEW_USER      = "oidc_new_user"
	CONDITION_OIDC_EXISTING_USER = "oidc_existing_user"
)

// GenericOIDCLoginNode verifies the provider's ID token before requesting
// additional claims from UserInfo. Both must identify the same subject.
var GenericOIDCLoginNode = &model.NodeDefinition{
	Name:            "genericOIDCLogin",
	PrettyName:      "Generic OIDC Login",
	Description:     "Logs in a user using a generic OIDC provider.",
	Category:        "OIDC",
	Type:            model.NodeTypeQueryWithLogic,
	RequiredContext: []string{},
	CustomConfigOptions: map[string]string{
		CONFIG_ISSUER:            "The issuer of the OIDC provider",
		CONFIG_CLIENT_ID:         "The client id of the OIDC provider",
		CONFIG_CLIENT_SECRET:     "The client secret of the OIDC provider",
		CONFIG_REDIRECT_URI:      "The redirect uri of the OIDC provider",
		CONFIG_SCOPE:             "The scope of the OIDC provider",
		CONFIG_CLAIMS:            "The claims of the OIDC provider",
		CONFIG_CLOCK_SKEW:        "Clock tolerance for iat and nbf in seconds (0–300, default 60)",
		CONFIG_TRUSTED_AUDIENCES: "Space-separated additional trusted ID token audiences",
	},
	OutputContext:        []string{"oidcLoginResult"},
	PossibleResultStates: []string{CONDITION_OIDC_FAILURE, CONDITION_OIDC_NEW_USER, CONDITION_OIDC_EXISTING_USER},
	PossiblePrompts: map[string]string{
		"__redirect": "The redirect url to the OIDC provider",
		"code":       "The code from the OIDC provider",
		"iss":        "Authorization response issuer",
		"state":      "The state from the OIDC provider",
	},
	Run: RunGenericOIDCLoginNode,
}

func RunGenericOIDCLoginNode(state *model.AuthenticationSession, node *model.GraphNode, input map[string]string, services *model.Repositories) (*model.NodeResult, error) {

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if state.Context == nil {
		state.Context = make(map[string]string)
	}
	oauth2Config, provider, issuer, err := getOauth2Config(ctx, node, state)
	if err != nil {
		return nil, fmt.Errorf("failed to get oauth2 config: %w", err)
	}

	if len(input) == 0 {
		var metadata struct {
			ResponseIssuer bool `json:"authorization_response_iss_parameter_supported"`
		}
		if err := provider.Claims(&metadata); err != nil {
			return nil, fmt.Errorf("invalid issuer metadata")
		}
		required := metadata.ResponseIssuer || node.CustomConfig["require_response_issuer"] == "true"
		return performOidcLogin(state, oauth2Config, issuer, required)
	}

	identity, err := finishOidcLogin(ctx, state, node, oauth2Config, provider, input, issuer)
	if err != nil {
		state.Context["oidc_error"] = err.Error()
		return model.NewNodeResultWithCondition(CONDITION_OIDC_FAILURE)
	}
	return initUserAndFinish(ctx, state, identity, services)
}

func performOidcLogin(state *model.AuthenticationSession, config *oauth2.Config, issuer string, required bool) (*model.NodeResult, error) {
	// Resuming the Auth UI can request the same prompt twice before the callback.
	if state.Context["oidc_state"] == "" || state.Context["oidc_nonce"] == "" || state.Context["oidc_issuer"] != issuer || state.Context["oidc_client"] != config.ClientID || state.Context["oidc_redirect_url"] != config.RedirectURL {
		state.Context["oidc_verifier"] = oauth2.GenerateVerifier()
		state.Context["oidc_issuer"] = issuer
		state.Context["oidc_client"] = config.ClientID
		delete(state.Context, "oidc_require_iss")
		state.Context["oidc_state"] = lib.GenerateSecureSessionID()
		state.Context["oidc_nonce"] = lib.GenerateSecureSessionID()
		state.Context["oidc_redirect_url"] = config.RedirectURL
	}
	if required {
		state.Context["oidc_require_iss"] = "true"
	}
	delete(state.Context, "oidc_error")
	return model.NewNodeResultWithPrompts(map[string]string{
		"__redirect": config.AuthCodeURL(state.Context["oidc_state"], oidc.Nonce(state.Context["oidc_nonce"]), oauth2.S256ChallengeOption(state.Context["oidc_verifier"])),
	})
}

func finishOidcLogin(ctx context.Context, state *model.AuthenticationSession, node *model.GraphNode, config *oauth2.Config, provider *oidc.Provider, input map[string]string, issuer string) (*attributes.OidcAttributeValue, error) {
	// Consume the transaction even when the provider returns an error.
	expectedState := state.Context["oidc_state"]
	nonce := state.Context["oidc_nonce"]
	redirect := state.Context["oidc_redirect_url"]
	expectedIssuer := state.Context["oidc_issuer"]
	expectedClient := state.Context["oidc_client"]
	required := state.Context["oidc_require_iss"] == "true" || node.CustomConfig["require_response_issuer"] == "true"
	verifier := state.Context["oidc_verifier"]
	delete(state.Context, "oidc_verifier")
	delete(state.Context, "oidc_issuer")
	delete(state.Context, "oidc_client")
	delete(state.Context, "oidc_require_iss")
	delete(state.Context, "oidc_state")
	delete(state.Context, "oidc_nonce")
	delete(state.Context, "oidc_redirect_url")

	if expectedState == "" || input["state"] != expectedState {
		return nil, fmt.Errorf("invalid state")
	}
	iss, present := input["iss"]
	if expectedIssuer != issuer || expectedClient != config.ClientID || ((required || present) && iss != expectedIssuer) {
		return nil, fmt.Errorf("invalid authorization response issuer")
	}
	if verifier == "" || nonce == "" || redirect == "" || redirect != config.RedirectURL {
		return nil, fmt.Errorf("invalid OIDC login session")
	}
	if input["code"] == "" || input["error"] != "" {
		return nil, fmt.Errorf("OIDC authorization failed")
	}

	token, err := config.Exchange(ctx, input["code"], oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, fmt.Errorf("OIDC token exchange failed")
	}
	idToken, err := verifyIDToken(ctx, provider, token, issuer, config.ClientID, nonce, node.CustomConfig)
	if err != nil {
		return nil, err
	}
	return getOidcAttributeValue(ctx, token, config, provider, idToken)
}

func initUserAndFinish(ctx context.Context, state *model.AuthenticationSession, oidcAttributeValue *attributes.OidcAttributeValue, services *model.Repositories) (*model.NodeResult, error) {

	// Check if we already have a user with the same oidc attribute value
	index := oidcAttributeValue.GetIndex()
	user, err := services.UserRepo.GetByAttributeIndex(ctx, model.AttributeTypeOidc, index)
	if err != nil {
		return nil, fmt.Errorf("failed to get user by index: %w", err)
	}

	// If the user is not known we init a new user in the context and add the oidc attribute
	if user == nil {
		user, err = services.UserRepo.NewUserModel(state)
		if err != nil {
			return nil, fmt.Errorf("failed to create user: %w", err)
		}
		user.AddAttribute(&model.UserAttribute{
			Index: &index,
			Type:  model.AttributeTypeOidc,
			Value: oidcAttributeValue,
		})

		state.User = user
		return model.NewNodeResultWithCondition(CONDITION_OIDC_NEW_USER)

	} else {
		// If the user already exists we dont update it but we return the user
		// this is to avoid any unintended side effects if the user attributes are changed on the federated provider
		// TODO: add a setting to enable this behavior so that user profile and claims are updated on the federated provider
		// as well as the acccess token and refresh token
		state.User = user
		return model.NewNodeResultWithCondition(CONDITION_OIDC_EXISTING_USER)
	}

}

func getOauth2Config(ctx context.Context, node *model.GraphNode, state *model.AuthenticationSession) (*oauth2.Config, *oidc.Provider, string, error) {

	// Get the provider
	provider, issuer, err := getProvider(ctx, node)
	if err != nil {
		return nil, nil, "", fmt.Errorf("failed to get provider: %w", err)
	}

	// Get client id from config
	clientId := node.CustomConfig[CONFIG_CLIENT_ID]
	if clientId == "" {
		return nil, nil, "", fmt.Errorf("client id is required")
	}

	// Get client secret from config
	clientSecret := node.CustomConfig[CONFIG_CLIENT_SECRET]
	if clientSecret == "" {
		return nil, nil, "", fmt.Errorf("client secret is required")
	}

	redirectUrl := getRedirectUrl(node, state)
	if redirectUrl == "" {
		return nil, nil, "", fmt.Errorf("redirect url is required")
	}

	scopes := []string{oidc.ScopeOpenID}
	requested := strings.Fields(node.CustomConfig[CONFIG_SCOPE])
	if len(requested) == 0 {
		requested = []string{"profile", "email"}
	}
	for _, scope := range requested {
		if scope != oidc.ScopeOpenID {
			scopes = append(scopes, scope)
		}
	}
	oauth2Config := oauth2.Config{
		ClientID:     clientId,
		ClientSecret: clientSecret,
		RedirectURL:  redirectUrl,

		// Discovery returns the OAuth2 endpoints.
		Endpoint: provider.Endpoint(),

		// "openid" is a required scope for OpenID Connect flows.
		Scopes: scopes,
	}

	return &oauth2Config, provider, issuer, nil
}

func getProvider(ctx context.Context, node *model.GraphNode) (*oidc.Provider, string, error) {

	// Get issuer from config
	issuer := node.CustomConfig[CONFIG_ISSUER]
	if issuer == "" {
		return nil, "", fmt.Errorf("issuer is required")
	}

	// Create provider
	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, "", fmt.Errorf("failed to create provider: %w", err)
	}

	return provider, issuer, nil
}

func getRedirectUrl(node *model.GraphNode, state *model.AuthenticationSession) string {

	// If we have a redirect url in the custom config we use that
	redirectUrl := node.CustomConfig[CONFIG_REDIRECT_URI]
	if redirectUrl != "" {
		return redirectUrl
	}

	// Otherwise we use the login url but directed to the Auth UI callback
	// We assumes the Auth UI is reachable at [RealmBaseUrl]/authui/[FlowRoute]/callback
	// We extract the flow route from the LoginUriBase which is [RealmBaseUrl]/api/v1/[FlowRoute]
	authUiCallbackURL := strings.Replace(state.LoginUriBase, "/api/v1/", "/authui/", 1) + "/callback"
	return authUiCallbackURL
}

// Get the oidc attribute value from the oauth2 token and config
func getOidcAttributeValue(ctx context.Context, oauth2Token *oauth2.Token, oauth2Config *oauth2.Config, provider *oidc.Provider, idToken *oidc.IDToken) (*attributes.OidcAttributeValue, error) {

	userInfo, err := provider.UserInfo(ctx, oauth2.StaticTokenSource(oauth2Token))
	if err != nil {
		return nil, fmt.Errorf("failed to get user info")
	}
	if userInfo.Subject != idToken.Subject {
		return nil, fmt.Errorf("UserInfo subject does not match ID token")
	}

	// The scope is wither the extra scope form the oauth2 token response or the oauth2 config scopes
	scopes := []string{}
	scope := oauth2Token.Extra("scope")
	if scope != nil {
		scopeString, ok := scope.(string)
		if !ok {
			return nil, fmt.Errorf("scope is not a string")
		}
		scopes = strings.Split(scopeString, " ")
	} else {
		scopes = oauth2Config.Scopes
	}

	claims := make(map[string]interface{})
	err = userInfo.Claims(&claims)
	if err != nil {
		return nil, fmt.Errorf("failed to get user info claims: %w", err)
	}

	return &attributes.OidcAttributeValue{
		Issuer:       idToken.Issuer,
		ClientId:     oauth2Config.ClientID,
		Scope:        strings.Join(scopes, " "),
		AccessToken:  oauth2Token.AccessToken,
		RefreshToken: oauth2Token.RefreshToken,
		ExpiresIn:    oauth2Token.ExpiresIn,
		Sub:          idToken.Subject,
		Claims:       claims,
	}, nil
}
