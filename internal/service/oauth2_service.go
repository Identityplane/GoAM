package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Identityplane/GoAM/internal/lib"
	"github.com/Identityplane/GoAM/internal/lib/oauth2"
	"github.com/Identityplane/GoAM/pkg/model"
	services_interface "github.com/Identityplane/GoAM/pkg/services"
)

// OAuth2Service handles OAuth2 related operations
type OAuth2Service struct {
}

// NewOAuth2Service creates a new OAuth2Service instance
func NewOAuth2Service() services_interface.OAuth2Service {
	return &OAuth2Service{}
}

func NewOAuth2Error(errorCode string, errorDescription string) *oauth2.OAuth2Error {
	errorResponse := oauth2.OAuth2Error{
		Error:            errorCode,
		ErrorDescription: errorDescription,
	}
	return &errorResponse
}

// ValidateOAuth2AuthorizationRequest validates the OAuth2 authorization request
func (s *OAuth2Service) ValidateOAuth2AuthorizationRequest(oauth2request *model.AuthorizeRequest, tenant, realm string, application *model.Application, flowId string) *oauth2.OAuth2Error {

	// Validate the redirect uri
	oauth2error := s.ValidateRedirectUri(oauth2request, application)
	if oauth2error != nil {
		return oauth2error
	}

	if oauth2request.ResponseType == "" {
		return NewOAuth2Error(oauth2.ErrorInvalidRequest, "Missing response_type")
	}
	if len(oauth2request.Scope) == 0 {
		return NewOAuth2Error(oauth2.ErrorInvalidScope, "Missing scope")
	}
	if oauth2request.HasPrompt("none") && len(strings.Fields(oauth2request.Prompt)) != 1 {
		return NewOAuth2Error(oauth2.ErrorInvalidRequest, "prompt none must appear alone")
	}
	if oauth2request.ResponseType != "code" {
		return NewOAuth2Error(oauth2.ErrorUnsupportedResponseType, "Only code is supported")
	}
	pkce := oauth2request.CodeChallenge != ""
	if pkce || oauth2request.CodeChallengeMethod != "" {
		raw, err := base64.RawURLEncoding.Strict().DecodeString(oauth2request.CodeChallenge)
		if oauth2request.CodeChallengeMethod != "S256" || err != nil || len(raw) != 32 || len(oauth2request.CodeChallenge) != 43 {
			return NewOAuth2Error(oauth2.ErrorInvalidRequest, "Expected S256 code challenge")
		}
	} else if !application.Confidential {
		return NewOAuth2Error(oauth2.ErrorInvalidRequest, "PKCE is required for public clients")
	}
	// A PKCE-only registration must never fall back to a plain code flow.
	if !slices.Contains(application.AllowedGrants, string(oauth2.Oauth2_AuthorizationCode)) && !(pkce && slices.Contains(application.AllowedGrants, string(oauth2.Oauth2_AuthorizationCodePKCE))) {
		return NewOAuth2Error(oauth2.ErrorUnauthorizedClient, "Grant type not allowed")
	}

	// Check if all requested scopes are allowed for each request scope
	for _, scope := range oauth2request.Scope {
		if !slices.Contains(application.AllowedScopes, scope) {
			return oauth2.NewOAuth2Error(oauth2.ErrorInvalidScope, "Invalid scope "+scope)
		}
	}

	// If there is no allowed authentication flow we fail with a server error
	if len(application.AllowedAuthenticationFlows) == 0 {
		return oauth2.NewOAuth2Error(oauth2.ErrorServerError, "Internal server error. No allowed authentication flows")
	}

	// Check if the flow is allowed for the application
	if !slices.Contains(application.AllowedAuthenticationFlows, flowId) {
		return oauth2.NewOAuth2Error(oauth2.ErrorUnauthorizedClient, "Flow not allowed")
	}

	// If all is good we return nil
	return nil
}

func (s *OAuth2Service) FinishOauth2AuthorizationEndpoint(session *model.AuthenticationSession, tenant, realm string) (*oauth2.AuthorizationResponse, *oauth2.OAuth2Error) {
	if session.Oauth2SessionInformation == nil {
		return nil, oauth2.NewOAuth2Error(oauth2.ErrorServerError, "Internal server error. No oauth2 session information")
	}

	if session.Oauth2SessionInformation.AuthorizeRequest == nil {
		return nil, oauth2.NewOAuth2Error(oauth2.ErrorServerError, "Internal server error. No authorize request")
	}

	// If there is no result yet the ProcessAuthRequest rendered a response and we can return here
	if session.Result == nil {
		return nil, oauth2.NewOAuth2Error(oauth2.ErrorServerError, "Internal server error. No result")
	}

	// if there is an error we return an oauth2 error
	if session.DidResultError() {
		return nil, oauth2.NewOAuth2Error(oauth2.ErrorServerError, "Internal server error. Unexpected result node")
	}

	// If the result node is a failure result we return an oauth2 error
	if !session.DidResultAuthenticated() {
		return nil, oauth2.NewOAuth2Error(oauth2.ErrorAccessDenied, "Authentication Failed")
	}

	// If the result user is is empty we return an error
	if session.Result.UserID == "" {
		return nil, oauth2.NewOAuth2Error(oauth2.ErrorServerError, "Internal server error. No user found in result")
	}

	// The the login graph does not set an auth_time we assume the user was authenticated as of now
	// If a session etc is used the graph needs to set the auth_time
	if session.Oauth2SessionInformation.AuthTime.IsZero() {
		session.Oauth2SessionInformation.AuthTime = time.Now()
	}

	// If all ok we create a client session and issue an auth code
	scope := session.Oauth2SessionInformation.AuthorizeRequest.Scope

	// Get the user claims
	userClaims, err := GetServices().UserClaimsService.GetUserClaims(*session.User, strings.Join(scope, " "), session.Oauth2SessionInformation)
	if err != nil {
		return nil, oauth2.NewOAuth2Error(oauth2.ErrorServerError, "Internal server error. Could not get user claims")
	}

	oidcSession := session.Oauth2SessionInformation
	if req := oidcSession.AuthorizeRequest.Claims; req != nil && slices.Contains(scope, "openid") {
		app, ok := GetServices().ApplicationService.GetApplication(tenant, realm, oidcSession.AuthorizeRequest.ClientID)
		if !ok {
			return nil, NewOAuth2Error(oauth2.ErrorUnauthorizedClient, "Unknown client")
		}
		available, err := GetServices().UserClaimsService.GetUserClaims(*session.User, strings.Join(app.AllowedScopes, " "), oidcSession)
		if err != nil {
			return nil, NewOAuth2Error(oauth2.ErrorServerError, "Unable to load claims")
		}
		oidcSession.IDTokenClaims = selectClaims(req.IDToken, userClaims, available, app)
		maps.Copy(userClaims, selectClaims(req.UserInfo, userClaims, available, app))
		if acr := req.IDToken["acr"]; acr != nil && acr.Essential {
			actual := oidcSession.Acr
			if session.Result.AuthLevel != "" {
				actual = string(session.Result.AuthLevel)
			}
			if actual == "" || !claimMatches(acr, actual) {
				return nil, NewOAuth2Error(oauth2.ErrorAccessDenied, "Requested authentication context unavailable")
			}
		}
	}
	// Create the client session
	authCode, _, err := GetServices().SessionsService.CreateAuthCodeSession(
		context.Background(),
		tenant,
		realm,
		session.Oauth2SessionInformation.AuthorizeRequest.ClientID,
		session.Result.UserID,
		scope,
		"authorization_code",
		session.Oauth2SessionInformation.AuthorizeRequest.CodeChallenge,
		session.Oauth2SessionInformation.AuthorizeRequest.CodeChallengeMethod,
		session,
		userClaims)

	if err != nil {
		return nil, oauth2.NewOAuth2Error(oauth2.ErrorServerError, "Internal server error. Could not create session")
	}

	// Create the authorization response
	response := oauth2.AuthorizationResponse{
		Code:  authCode,
		State: session.Oauth2SessionInformation.AuthorizeRequest.State,
		Iss:   session.Oauth2SessionInformation.AuthorizeRequest.Issuer,
	}

	return &response, nil
}

func (s *OAuth2Service) ProcessTokenRequest(tenant, realm string, tokenRequest *oauth2.Oauth2TokenRequest, clientAuthentication *oauth2.Oauth2ClientAuthentication) (*oauth2.Oauth2TokenResponse, *oauth2.OAuth2Error) {

	if tokenRequest.ClientID != clientAuthentication.ClientID {
		return nil, NewOAuth2Error(oauth2.ErrorInvalidRequest, "Client ID mismatch")
	}
	// First we need to validate the client authentication if the client is confidential
	application, ok := GetServices().ApplicationService.GetApplication(tenant, realm, tokenRequest.ClientID)
	if !ok {
		return nil, NewOAuth2Error(oauth2.ErrorInvalidClient, "Invalid client authentication")
	}

	if application.Confidential {

		valid, err := GetServices().ApplicationService.VerifyClientSecret(tenant, realm, clientAuthentication.ClientID, clientAuthentication.ClientSecret)
		if err != nil {
			return nil, NewOAuth2Error(oauth2.ErrorServerError, "Internal server error. Could not verify client secret")
		}

		if !valid {
			return nil, NewOAuth2Error(oauth2.ErrorInvalidClient, "Invalid client authentication")
		}
	}

	switch tokenRequest.GrantType {
	case "":
		return nil, NewOAuth2Error(oauth2.ErrorInvalidRequest, "Missing grant_type")
	case "authorization_code":
		if tokenRequest.Code == "" {
			return nil, NewOAuth2Error(oauth2.ErrorInvalidRequest, "Missing code")
		}
	case "refresh_token":
		if tokenRequest.RefreshToken == "" {
			return nil, NewOAuth2Error(oauth2.ErrorInvalidRequest, "Missing refresh_token")
		}
	case "client_credentials":
	default:
		return nil, NewOAuth2Error(oauth2.ErrorUnsupportedGrantType, "Unsupported grant type")
	}
	// Ensure that the grant_type is allowed for the application, we check this already in the validateOAuth2AuthorizationRequest
	// but for the token request or refresh token we need to check if again

	if slices.Contains(application.AllowedGrants, string(oauth2.Oauth2_AuthorizationCodePKCE)) && tokenRequest.GrantType == "authorization_code" {
		// special case for the pkce flow
	} else if !slices.Contains(application.AllowedGrants, tokenRequest.GrantType) {
		return nil, NewOAuth2Error(oauth2.ErrorUnauthorizedClient, "Grant type not allowed")
	}

	// if the grant type is authorization_code we need to create an access token by looking up the auth code in the client sessions
	switch tokenRequest.GrantType {
	case "authorization_code":

		return s.processTokenRequestForAuthorizationCodeGrant(tenant, realm, tokenRequest, clientAuthentication, application)
	case "refresh_token":

		return s.processTokenRequestForRefreshTokenGrant(tenant, realm, tokenRequest, clientAuthentication, application)

	case "client_credentials":

		return s.processTokenRequestForClientCredentialsGrant(tenant, realm, tokenRequest, clientAuthentication, application)
	}

	return nil, NewOAuth2Error(oauth2.ErrorInvalidRequest, "Invalid grant type")
}

func (s *OAuth2Service) processTokenRequestForClientCredentialsGrant(tenant string, realm string, tokenRequest *oauth2.Oauth2TokenRequest, clientAuthentication *oauth2.Oauth2ClientAuthentication, application *model.Application) (*oauth2.Oauth2TokenResponse, *oauth2.OAuth2Error) {

	// Ensure that this is only allowed for confidential applications
	if !application.Confidential {
		return nil, NewOAuth2Error(oauth2.ErrorUnauthorizedClient, "Client credentials grant only allowed for confidential applications")
	}

	// Ensure that the scope is allowed for the application
	scopes := strings.Fields(tokenRequest.Scope)
	for _, scope := range scopes {
		if !slices.Contains(application.AllowedScopes, scope) {
			return nil, NewOAuth2Error(oauth2.ErrorInvalidScope, "Invalid scope "+scope)
		}
	}

	// Client authentication has already been validated by the ProcessTokenRequest
	// so we can directly generate the token response
	tokenResponse, err := s.generateTokenResponseForClientCredentialsGrant(application, scopes)
	if err != nil {
		return nil, NewOAuth2Error(oauth2.ErrorServerError, "Internal server error. Could not generate token response")
	}

	return tokenResponse, nil

}

func (s *OAuth2Service) generateTokenResponseForClientCredentialsGrant(application *model.Application, scopes []string) (*oauth2.Oauth2TokenResponse, *oauth2.OAuth2Error) {

	accessToken, expiresIn, scope, tokenType, err := s.generateAccessTokenForClientCredentialsGrant(application, scopes)
	if err != nil {
		return nil, NewOAuth2Error(oauth2.ErrorServerError, "Internal server error. Could not generate token response")
	}

	return &oauth2.Oauth2TokenResponse{
		AccessToken: accessToken,
		ExpiresIn:   expiresIn,
		Scope:       scope,
		TokenType:   tokenType,
	}, nil
}

func (s *OAuth2Service) processTokenRequestForRefreshTokenGrant(tenant string, realm string, tokenRequest *oauth2.Oauth2TokenRequest, clientAuthentication *oauth2.Oauth2ClientAuthentication, application *model.Application) (*oauth2.Oauth2TokenResponse, *oauth2.OAuth2Error) {

	session, err := GetServices().SessionsService.LoadGrant(context.Background(), tenant, realm, tokenRequest.ClientID, tokenRequest.RefreshToken, true)
	if err != nil {
		return nil, NewOAuth2Error(oauth2.ErrorServerError, "Unable to read grant")
	}
	if session == nil {
		return nil, NewOAuth2Error(oauth2.ErrorInvalidGrant, "Invalid refresh token")
	}
	return s.generateTokenResponse(session, nil, application)
}

func (s *OAuth2Service) processTokenRequestForAuthorizationCodeGrant(tenant, realm string, req *oauth2.Oauth2TokenRequest, client *oauth2.Oauth2ClientAuthentication, app *model.Application) (*oauth2.Oauth2TokenResponse, *oauth2.OAuth2Error) {
	session, err := GetServices().SessionsService.LoadGrant(context.Background(), tenant, realm, client.ClientID, req.Code, false)
	if err != nil {
		return nil, NewOAuth2Error(oauth2.ErrorServerError, "Unable to read grant")
	}
	if session == nil {
		return nil, NewOAuth2Error(oauth2.ErrorInvalidGrant, "Invalid authorization code")
	}
	var login model.AuthenticationSession
	if err = json.Unmarshal([]byte(session.LoginSessionJson), &login); err != nil || login.Oauth2SessionInformation == nil || login.Oauth2SessionInformation.AuthorizeRequest == nil {
		return nil, NewOAuth2Error(oauth2.ErrorInvalidGrant, "Invalid authorization session")
	}
	if err := validateCodeBinding(req, session, login.Oauth2SessionInformation.AuthorizeRequest, app.Confidential); err != nil {
		return nil, err
	}
	return s.generateTokenResponse(session, &login, app)
}

func validateCodeBinding(req *oauth2.Oauth2TokenRequest, session *model.ClientSession, original *model.AuthorizeRequest, confidential bool) *oauth2.OAuth2Error {
	if original.RedirectURI != "" && req.RedirectURI == "" {
		return NewOAuth2Error(oauth2.ErrorInvalidRequest, "Missing redirect_uri")
	}
	if req.RedirectURI != original.RedirectURI {
		return NewOAuth2Error(oauth2.ErrorInvalidGrant, "Redirect URI mismatch")
	}
	if session.CodeChallenge != "" {
		valid, err := oauth2.VerifyCodeChallenge(req.CodeVerifier, session.CodeChallenge)
		if session.CodeChallengeMethod != "S256" || err != nil || !valid {
			return NewOAuth2Error(oauth2.ErrorInvalidGrant, "Invalid code verifier")
		}
	} else if !confidential || req.CodeVerifier != "" {
		return NewOAuth2Error(oauth2.ErrorInvalidGrant, "Missing code challenge")
	}
	return nil
}

func (s *OAuth2Service) generateTokenResponse(source *model.ClientSession, login *model.AuthenticationSession, app *model.Application) (*oauth2.Oauth2TokenResponse, *oauth2.OAuth2Error) {
	result := &oauth2.Oauth2TokenResponse{TokenType: "Bearer", Scope: source.Scope, ExpiresIn: app.AccessTokenLifetime}
	if login != nil && slices.Contains(strings.Fields(source.Scope), "openid") {
		id, err := s.generateIdToken(source, login, app, source.Claims)
		if err != nil {
			return nil, NewOAuth2Error(oauth2.ErrorServerError, "Unable to issue ID token")
		}
		result.IDToken = id
	}
	now := time.Now()
	newToken := func(lifetime int) *model.ClientSession {
		return &model.ClientSession{Tenant: source.Tenant, Realm: source.Realm, ClientSessionID: lib.GenerateSecureSessionID(), ClientID: source.ClientID,
			UserID: source.UserID, GrantType: source.GrantType, Scope: source.Scope, Claims: source.Claims, Created: now, Expire: now.Add(time.Duration(lifetime) * time.Second)}
	}
	access := newToken(result.ExpiresIn)
	result.AccessToken = lib.GenerateSecureSessionID()
	access.AccessTokenHash = lib.HashString(result.AccessToken)
	tokens := []*model.ClientSession{access}
	if slices.Contains(app.AllowedGrants, string(oauth2.Oauth2_RefreshToken)) {
		lifetime := app.RefreshTokenLifetime
		if lifetime == 0 {
			lifetime = 60 * 60 * 24 * 365 * 100
		}
		refresh := newToken(lifetime)
		result.RefreshToken = lib.GenerateSecureSessionID()
		refresh.RefreshTokenHash = lib.HashString(result.RefreshToken)
		tokens = append(tokens, refresh)
	}
	ok, err := GetServices().SessionsService.ExchangeGrant(context.Background(), source, tokens...)
	if err != nil {
		return nil, NewOAuth2Error(oauth2.ErrorServerError, "Unable to issue tokens")
	}
	if !ok {
		return nil, NewOAuth2Error(oauth2.ErrorInvalidGrant, "Grant already used")
	}
	return result, nil
}

func (s *OAuth2Service) generateIdToken(session *model.ClientSession, loginSession *model.AuthenticationSession, application *model.Application, userClaims map[string]interface{}) (string, error) {

	// Load the user from the login session
	if loginSession.User == nil {
		return "", fmt.Errorf("internal server error. User is nil")
	}

	otherClaims, err := s.GetOtherJwtClaims(session.Tenant, session.Realm, session.ClientID, loginSession.Oauth2SessionInformation)
	if err != nil {
		return "", fmt.Errorf("internal server error. Could not get other claims")
	}

	// if we have a nonce in the login session we add it to the claims
	if loginSession.Oauth2SessionInformation.AuthorizeRequest.Nonce != "" {
		otherClaims["nonce"] = loginSession.Oauth2SessionInformation.AuthorizeRequest.Nonce
	}

	// if we have a auth_time in the login session we add it to the claims
	if loginSession.Result.AuthLevel != "" {
		otherClaims["acr"] = loginSession.Result.AuthLevel
	}

	jwtUserClaims := make(map[string]any)
	maps.Copy(jwtUserClaims, loginSession.Oauth2SessionInformation.IDTokenClaims)
	if userClaims["sub"] != nil {
		jwtUserClaims["sub"] = userClaims["sub"]
	}
	if userClaims["auth_time"] != nil {
		jwtUserClaims["auth_time"] = userClaims["auth_time"]
	}

	// Merge the claims into the final set
	claims := maps.Clone(jwtUserClaims)
	for k, v := range otherClaims {
		claims[k] = v
	}

	// Sign the token using the JWT service
	token, err := GetServices().JWTService.SignIDToken(session.Tenant, session.Realm, application.IdTokenAlgorithm, claims)
	if err != nil {
		return "", fmt.Errorf("internal server error. Could not sign token: %w", err)
	}

	return token, nil
}

func (s *OAuth2Service) generateAccessTokenForClientCredentialsGrant(application *model.Application, scopes []string) (string, int, string, string, error) {

	// First we generate the access token
	expiresIn := application.AccessTokenLifetime
	tokenType := "Bearer"
	tenant := application.Tenant
	realm := application.Realm
	clientId := application.ClientId
	userId := ""
	scope := strings.Join(scopes, " ")

	// Then we store it into the client sessions database using the service
	accessToken, _, err := GetServices().SessionsService.CreateAccessTokenSession(context.Background(), tenant, realm, clientId, userId, scopes, string(oauth2.Oauth2_ClientCredentials), expiresIn, nil)

	if err != nil {
		return "", 0, "", "", fmt.Errorf("internal server error. Could not create access token session: %w", err)
	}

	return accessToken, expiresIn, scope, tokenType, nil
}

func (s *OAuth2Service) GetOtherJwtClaims(tenant, realm, client_id string, oauth2Session *model.Oauth2Session) (map[string]interface{}, error) {

	// Issuer
	claims := make(map[string]interface{})

	// We need to load the realm to load the signing key
	loadedRealm, ok := GetServices().RealmService.GetRealm(tenant, realm)
	if !ok {
		return nil, fmt.Errorf("internal server error. Could not get realm")
	}

	// Load the application
	application, ok := GetServices().ApplicationService.GetApplication(tenant, realm, client_id)
	if !ok {
		return nil, fmt.Errorf("internal server error. Could not get application")
	}

	now := time.Now()

	claims["iss"] = loadedRealm.Config.BaseUrl
	if oauth2Session != nil && oauth2Session.AuthorizeRequest != nil && oauth2Session.AuthorizeRequest.Issuer != "" {
		claims["iss"] = oauth2Session.AuthorizeRequest.Issuer
	}
	claims["aud"] = application.ClientId
	lifetime := application.IdTokenLifetime
	if lifetime <= 0 {
		lifetime = application.AccessTokenLifetime
	}
	claims["exp"] = now.Add(time.Duration(lifetime) * time.Second).Unix()
	claims["iat"] = now.Unix()
	claims["nbf"] = now.Unix()
	claims["jti"] = lib.GenerateSecureSessionID()

	// If we have an acr value in the context we add it to the claims
	if oauth2Session != nil && oauth2Session.Acr != "" {
		claims["acr"] = oauth2Session.Acr
	}

	return claims, nil
}

// ToQueryString converts the AuthorizationResponse to a URL query string
func (s *OAuth2Service) ToQueryString(response *oauth2.AuthorizationResponse) string {
	params := url.Values{}
	params.Add("code", response.Code)
	if response.State != "" {
		params.Add("state", response.State)
	}
	if response.Iss != "" {
		params.Add("iss", response.Iss)
	}
	return params.Encode()
}

// IntrospectAccessToken introspects an OAuth2 access token and returns information about it
func (s *OAuth2Service) IntrospectAccessToken(tenant, realm string, tokenIntrospectionRequest *oauth2.TokenIntrospectionRequest) (*oauth2.TokenIntrospectionResponse, *oauth2.OAuth2Error) {

	// Load the session from the token
	session, err := GetServices().SessionsService.GetClientSessionByAccessToken(context.Background(), tenant, realm, tokenIntrospectionRequest.Token)
	if err != nil {
		return nil, NewOAuth2Error(oauth2.ErrorServerError, "internal server error. Could not get client session")
	}

	// If no session found, token is not active
	if session == nil {
		return &oauth2.TokenIntrospectionResponse{Active: false}, nil
	}

	loadedRealm, ok := GetServices().RealmService.GetRealm(tenant, realm)
	if !ok {
		return nil, NewOAuth2Error(oauth2.ErrorServerError, "internal server error. Could not get realm")
	}

	issuer := loadedRealm.Config.BaseUrl

	// Create the introspection response
	response := &oauth2.TokenIntrospectionResponse{
		Active:    true,
		Scope:     session.Scope,
		ClientID:  session.ClientID,
		TokenType: "Bearer",
		Exp:       session.Expire.Unix(),
		Iat:       session.Created.Unix(),
		Nbf:       session.Created.Unix(),
		Aud:       session.ClientID,
		Iss:       issuer,
		Jti:       session.ClientSessionID,
	}

	// If we have a user ID, add user-related fields
	if session.UserID != "" {
		user, err := GetServices().UserService.GetUserByID(context.Background(), tenant, realm, session.UserID)

		if err != nil {
			return nil, NewOAuth2Error(oauth2.ErrorServerError, "internal server error. Could not get user")
		}

		if user == nil {
			return nil, NewOAuth2Error(oauth2.ErrorServerError, "internal server error. Invalid token")
		}

		response.Sub = user.ID

	}

	return response, nil
}

func (s *OAuth2Service) ValidateRedirectUri(oauth2request *model.AuthorizeRequest, application *model.Application) *oauth2.OAuth2Error {

	// A registered prefix cannot authorize an arbitrary callback.
	if oauth2request.RedirectURI == "" || strings.Contains(oauth2request.RedirectURI, "#") {
		return NewOAuth2Error(oauth2.ErrorInvalidRequest, "Invalid redirect URI")
	}
	if !slices.Contains(application.RedirectUris, oauth2request.RedirectURI) {
		return oauth2.NewOAuth2Error(oauth2.ErrorInvalidRequest, "Invalid redirect URI")
	}

	return nil
}
