package oauth2

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"

	"github.com/Identityplane/GoAM/internal/auth/graph"
	"github.com/Identityplane/GoAM/internal/lib/oauth2"
	"github.com/Identityplane/GoAM/internal/logger"
	"github.com/Identityplane/GoAM/internal/service"
	"github.com/Identityplane/GoAM/internal/web/auth"
	"github.com/Identityplane/GoAM/internal/web/webutils"
	"github.com/Identityplane/GoAM/pkg/model"
	services_interface "github.com/Identityplane/GoAM/pkg/services"
	"github.com/valyala/fasthttp"
)

// HandleAuthorizeEndpoint handles the OAuth2 authorization endpoint
// @Summary OAuth2 Authorization Endpoint
// @Description Handles the OAuth2 authorization request and redirects to the client's redirect URI
// @Tags OAuth2
// @Produce json
// @Param tenant path string true "Tenant ID"
// @Param realm path string true "Realm ID"
// @Param client_id query string true "Client ID"
// @Param redirect_uri query string true "Redirect URI"
// @Param response_type query string true "Response Type"
// @Param scope query string true "Scope"
// @Param state query string false "State"
// @Param code_challenge query string false "Code Challenge"
// @Param code_challenge_method query string false "Code Challenge Method"
// @Success 303 {string} string "Redirect to client's redirect URI"
// @Failure 400 {string} string "Invalid request parameters"
// @Failure 500 {string} string "Internal Server Error"
// @Router /{tenant}/{realm}/oauth2/authorize [get]
func HandleAuthorizeEndpoint(ctx *fasthttp.RequestCtx) {
	handleAuthorize(ctx, ctx.QueryArgs())
}

// HandleAuthorizePostEndpoint accepts a form-encoded authorization request.
// @Summary OAuth2 Authorization Endpoint (POST)
// @Tags OAuth2
// @Accept x-www-form-urlencoded
// @Produce json
// @Param tenant path string true "Tenant ID"
// @Param realm path string true "Realm ID"
// @Param client_id formData string true "Client ID"
// @Param redirect_uri formData string true "Redirect URI"
// @Param response_type formData string true "Response Type"
// @Param scope formData string true "Scope"
// @Param state formData string false "State"
// @Param code_challenge formData string false "Code Challenge"
// @Param code_challenge_method formData string false "Code Challenge Method"
// @Success 303 {string} string "Redirect to client's redirect URI"
// @Failure 400 {string} string "Invalid request parameters"
// @Failure 500 {string} string "Internal Server Error"
// @Router /{tenant}/{realm}/oauth2/authorize [post]
func HandleAuthorizePostEndpoint(ctx *fasthttp.RequestCtx) {
	handleAuthorize(ctx, ctx.PostArgs())
}

func handleAuthorize(ctx *fasthttp.RequestCtx, args *fasthttp.Args) {
	tenant := ctx.UserValue("tenant").(string)
	realm := ctx.UserValue("realm").(string)
	flowId := string(args.Peek("flow"))
	seen := map[string]bool{}
	repeated := false
	args.VisitAll(func(key, _ []byte) {
		if seen[string(key)] {
			repeated = true
		}
		seen[string(key)] = true
	})
	if repeated {
		RenderOauth2ErrorWithoutRedirect(ctx, oauth2.ErrorInvalidRequest, "Duplicate authorization parameter")
		return
	}

	oauth2request := &model.AuthorizeRequest{
		ClientID:            string(args.Peek("client_id")),
		RedirectURI:         string(args.Peek("redirect_uri")),
		ResponseType:        string(args.Peek("response_type")),
		Scope:               strings.Fields(string(args.Peek("scope"))),
		State:               string(args.Peek("state")),
		CodeChallenge:       string(args.Peek("code_challenge")),
		CodeChallengeMethod: string(args.Peek("code_challenge_method")),

		Nonce:     string(args.Peek("nonce")),
		Prompt:    string(args.Peek("prompt")),
		AcrValues: strings.Split(string(args.Peek("acr_values")), " "),
		Request:   string(args.Peek("request")),
	}

	// Load the client from the database
	application, ok := service.GetServices().ApplicationService.GetApplication(tenant, realm, oauth2request.ClientID)
	if !ok {
		RenderOauth2ErrorWithoutRedirect(ctx, oauth2.ErrorUnauthorizedClient, "Invalid client ID")
		return
	}

	if len(application.RedirectUris) == 0 {
		RenderOauth2ErrorWithoutRedirect(ctx, oauth2.ErrorInvalidRequest, "No redirect URI found for client")
		return
	}

	// A rejected callback must never result in a redirect, even to a default URI.
	oauth2error := service.GetServices().OAuth2Service.ValidateRedirectUri(oauth2request, application)
	if oauth2error != nil {
		RenderOauth2ErrorWithoutRedirect(ctx, oauth2error.Error, oauth2error.ErrorDescription)
		return
	}
	redirectUri := oauth2request.RedirectURI

	loadedRealm, found := service.GetServices().RealmService.GetRealm(tenant, realm)
	if !found {
		RenderOauth2ErrorWithoutRedirect(ctx, oauth2.ErrorInvalidRequest, "Unknown realm")
		return
	}
	oauth2request.Issuer = webutils.GetUrlForRealm(ctx, loadedRealm.Config)
	reject := func(code, msg string) { RenderOauth2Error(ctx, code, msg, oauth2request, redirectUri, application) }
	if args.Has("max_age") {
		maxAge, err := args.GetUint("max_age")
		if err != nil || int64(maxAge) > 9223372036 {
			reject(oauth2.ErrorInvalidRequest, "Invalid max_age")
			return
		}
		oauth2request.MaxAge = &maxAge
	}
	if args.Has("request_uri") {
		reject(oauth2.ErrorRequestURINotSupported, "Request URI not supported")
		return
	}
	if args.Has("claims") {
		if err := json.Unmarshal(args.Peek("claims"), &oauth2request.Claims); err != nil || oauth2request.Claims == nil {
			reject(oauth2.ErrorInvalidRequest, "Invalid claims request")
			return
		}
		for _, group := range []map[string]*model.ClaimRequest{oauth2request.Claims.IDToken, oauth2request.Claims.UserInfo} {
			for _, claim := range group {
				if claim != nil && claim.Value != nil && claim.Values != nil {
					reject(oauth2.ErrorInvalidRequest, "Incompatible claim constraints")
					return
				}
			}
		}
		if acr := oauth2request.Claims.IDToken["acr"]; acr != nil {
			values := acr.Values
			if acr.Value != nil {
				values = []any{acr.Value}
			}
			for _, v := range values {
				if str, ok := v.(string); ok {
					oauth2request.AcrValues = append(oauth2request.AcrValues, str)
				}
			}
		}
	}

	// Request objects are unsupported (OIDC Core 6.1).
	if oauth2request.Request != "" {
		RenderOauth2Error(ctx, oauth2.ErrorRequestNotSupported, "Request object not supported", oauth2request, redirectUri, nil)
		return
	}

	// If there are no allowed flows we return an error
	if len(application.AllowedAuthenticationFlows) == 0 {
		RenderOauth2Error(ctx, oauth2.ErrorInvalidRequest, "No allowed authentication flows", oauth2request, redirectUri, application)
		return
	}

	flowId, acrValue, err := getFlowIdForRequest(flowId, oauth2request, application)
	if err != nil {
		RenderOauth2Error(ctx, oauth2.ErrorInvalidRequest, err.Error(), oauth2request, redirectUri, application)
		return
	}

	// Load the flow
	flow, ok := service.GetServices().FlowService.GetFlowById(tenant, realm, flowId)
	if !ok {
		RenderOauth2Error(ctx, oauth2.ErrorInvalidRequest, "Flow not found: "+flowId, oauth2request, redirectUri, application)
		return
	}

	// Load the flow for execution
	flow, ok = service.GetServices().FlowService.GetFlowForExecution(flow.Route, loadedRealm)
	if !ok {
		RenderOauth2Error(ctx, oauth2.ErrorInvalidRequest, "Cannot load flow for execution: "+flowId, oauth2request, redirectUri, application)
		return
	}

	// Validate and process the authorization request
	oauth2error = service.GetServices().OAuth2Service.ValidateOAuth2AuthorizationRequest(oauth2request, tenant, realm, application, flowId)
	if oauth2error != nil {
		RenderOauth2Error(ctx, oauth2error.Error, oauth2error.ErrorDescription, oauth2request, redirectUri, application)
		return
	}

	// We create a new session for this auth request
	var session *model.AuthenticationSession
	var authErr *model.AuthError
	session, authErr = CreateSessionForOauth2Flow(ctx, loadedRealm.Config, flow, oauth2request, acrValue)
	if authErr != nil {
		RenderOauth2Error(ctx, oauth2.ErrorServerError, "Internal server error. Cannot create session", oauth2request, redirectUri, application)
		return
	}

	session, oauth2error = peekGraphExecutionForPromptParameter(session, flow, loadedRealm)

	if oauth2error != nil {
		RenderOauth2Error(ctx, oauth2error.Error, oauth2error.ErrorDescription, oauth2request, redirectUri, application)
		return
	}

	// Set the http auth context to the response
	auth.SetHttpAuthContextToResponse(session, ctx, loadedRealm.Config)

	// If the resulting state is a result node we directly process the FinishOauth2AuthorizationEndpoint
	if session.Result != nil {
		ctx.SetUserValue("session", session)
		FinishOauth2AuthorizationEndpoint(ctx)
		return
	}

	// Save the session
	service.GetServices().SessionsService.CreateOrUpdateAuthenticationSession(ctx, tenant, realm, *session)

	// Add a cookie with the session id

	// Redirect to the login page
	webutils.RedirectTo(ctx, session.LoginUriNext)
}

// This functions starts the graph execution and peeks if there is a prompt
// This is needed for the OIDC prompt parameter to check if the user is prompted or not
func peekGraphExecutionForPromptParameter(session *model.AuthenticationSession, flow *model.Flow, loadedRealm *services_interface.LoadedRealm) (*model.AuthenticationSession, *oauth2.OAuth2Error) {

	// Check if service registry is initialized
	registry := loadedRealm.Repositories
	if registry == nil {
		return nil, &oauth2.OAuth2Error{Error: oauth2.ErrorServerError, ErrorDescription: "Internal server error. Service registry not initialized"}
	}

	// if the flow has no definition we return an error
	if flow.Definition == nil {
		return nil, &oauth2.OAuth2Error{Error: oauth2.ErrorServerError, ErrorDescription: "Internal server error. Flow has no definition"}
	}

	// Run the flow engine with the current state and input
	newSession, err := graph.Run(flow.Definition, session, nil, registry)
	if err != nil {
		log := logger.GetGoamLogger()
		log.Debug().Err(err).Msg("flow resulted in error")
		return nil, &oauth2.OAuth2Error{Error: oauth2.ErrorServerError, ErrorDescription: "Internal server error. Flow resulted in error"}
	}

	// Check if the flow completed successfully (has a result)
	// If it has a result, it doesn't ask for prompts regardless of the Prompts field
	flowCompleted := (newSession.Result != nil)

	// Check if there is prompt or a result
	// If the flow completed, it doesn't ask for prompts
	asksForPrompts := !flowCompleted && (newSession.Prompts != nil)

	// If prompt parameter is set to none but there is prompt to the user we return an error
	if session.Oauth2SessionInformation.AuthorizeRequest.HasPrompt("none") && asksForPrompts {
		return nil, &oauth2.OAuth2Error{Error: oauth2.ErrorLoginRequired, ErrorDescription: "Login required"}
	}

	// If prompt parameter is set to login but the flow completed without asking for prompts,
	// this is an error because prompt=login requires user interaction
	if session.Oauth2SessionInformation.AuthorizeRequest.HasPrompt("login") && flowCompleted {
		return nil, &oauth2.OAuth2Error{Error: oauth2.ErrorServerError, ErrorDescription: "No login required but prompt parameter is set to login"}
	}

	return newSession, nil
}

// FinishOauth2AuthorizationEndpoint finishes the OAuth2 authorization endpoint
// This endpoint is called by the login page after the flow has been completed

func FinishOauth2AuthorizationEndpoint(ctx *fasthttp.RequestCtx) {
	tenant := ctx.UserValue("tenant").(string)
	realm := ctx.UserValue("realm").(string)

	// Load session from contex if available
	var session *model.AuthenticationSession
	sessionAny := ctx.UserValue("session")
	if sessionAny != nil {
		session = ctx.UserValue("session").(*model.AuthenticationSession)
	}

	// Otherwise load session from cookie
	if session == nil {
		// if the session is not already set we try to get it from the session service
		var ok bool
		session, ok = auth.GetAuthenticationSession(ctx, tenant, realm)

		// If no session is found we return an error as finish authrotize needs a session
		// as this should never happen we return it as internal error so that we can log it
		if !ok {
			RenderOauth2ErrorWithoutRedirect(ctx, oauth2.ErrorServerError, "Internal server error. No session")
			return
		}
	}

	// We can use it here as it was validated before in the authorize endpoint, otherwise no session would be created
	redirectUri := session.Oauth2SessionInformation.AuthorizeRequest.RedirectURI
	oauth2request := session.Oauth2SessionInformation.AuthorizeRequest

	// Get the authorization response
	response, oauth2error := service.GetServices().OAuth2Service.FinishOauth2AuthorizationEndpoint(session, tenant, realm)
	if oauth2error != nil {
		RenderOauth2Error(ctx, oauth2error.Error, oauth2error.ErrorDescription, oauth2request, redirectUri, nil)
		return
	}

	// Build the redirect URL with the response parameters
	redirectURL := appendResponse(redirectUri, service.GetServices().OAuth2Service.ToQueryString(response))

	// Set the response headers
	ctx.SetStatusCode(fasthttp.StatusSeeOther)
	ctx.Response.Header.Set("Location", redirectURL)
	ctx.Response.Header.Set("Cache-Control", "no-store")
	ctx.Response.Header.Set("Pragma", "no-cache")
}

// HandleTokenEndpoint handles the OAuth2 token endpoint
// @Summary OAuth2 Token Endpoint
// @Description Handles the OAuth2 token request and returns a token response
// @Tags OAuth2
// @Accept x-www-form-urlencoded
// @Produce json
// @Param tenant path string true "Tenant ID"
// @Param realm path string true "Realm ID"
// @Param code formData string false "Authorization code"
// @Param code_verifier formData string false "Code verifier"
// @Param client_id formData string true "Client ID"
// @Param client_secret formData string true "Client Secret"
// @Param grant_type formData string true "Grant Type"
// @Param refresh_token formData string false "Refresh Token"
// @Param scope formData string false "Scope"
// @Success 200 {object} oauth2.Oauth2TokenResponse "Token response"
// @Failure 400 {string} string "Bad Request - Invalid request body"
// @Failure 500 {string} string "Internal Server Error"
// @Router /{tenant}/{realm}/oauth2/token [post]
func HandleTokenEndpoint(ctx *fasthttp.RequestCtx) {
	tenant := ctx.UserValue("tenant").(string)
	realm := ctx.UserValue("realm").(string)

	tokenRequest := &oauth2.Oauth2TokenRequest{}

	// parse request parameter from application/x-www-form-urlencoded
	body := ctx.PostBody()
	bodyParams, err := url.ParseQuery(string(body))
	if err != nil {
		RenderOauth2ErrorWithoutRedirect(ctx, oauth2.ErrorInvalidRequest, "Invalid request body")
		return
	}

	for _, values := range bodyParams {
		if len(values) > 1 {
			RenderOauth2ErrorWithoutRedirect(ctx, oauth2.ErrorInvalidRequest, "Duplicate token parameter")
			return
		}
	}
	if len(ctx.Request.Header.Peek("Authorization")) > 0 && bodyParams.Has("client_secret") {
		RenderOauth2ErrorWithoutRedirect(ctx, oauth2.ErrorInvalidRequest, "Multiple authentication methods")
		return
	}
	tokenRequest.RedirectURI = bodyParams.Get("redirect_uri")
	// parse the body parameters to the token request
	tokenRequest.Code = bodyParams.Get("code")
	tokenRequest.CodeVerifier = bodyParams.Get("code_verifier")
	tokenRequest.ClientID = bodyParams.Get("client_id")
	tokenRequest.GrantType = bodyParams.Get("grant_type")
	tokenRequest.RefreshToken = bodyParams.Get("refresh_token")
	tokenRequest.Scope = bodyParams.Get("scope")

	// Parse the client authentication
	clientAuthentication := getClientAuthenticationFromRequest(ctx)

	// If the client_id it not set in the body we take it from the client authentication
	if tokenRequest.ClientID == "" {
		tokenRequest.ClientID = clientAuthentication.ClientID
	}

	// Process the token request
	tokenResponse, oauthError := service.GetServices().OAuth2Service.ProcessTokenRequest(tenant, realm, tokenRequest, &clientAuthentication)
	if oauthError != nil {
		RenderOauth2ErrorWithoutRedirect(ctx, oauthError.Error, oauthError.ErrorDescription)
		return
	}

	// Set the response headers
	ctx.SetStatusCode(fasthttp.StatusOK)
	ctx.SetContentType("application/json")
	ctx.Response.Header.Set("Cache-Control", "no-store")
	ctx.Response.Header.Set("Pragma", "no-cache")

	// Set the body to the token response
	jsonData, err := json.MarshalIndent(tokenResponse, "", "  ")
	if err != nil {
		RenderOauth2ErrorWithoutRedirect(ctx, oauth2.ErrorServerError, "Internal server error. Cannot marshal token response")
		return
	}

	ctx.SetBody(jsonData)
}

func getClientAuthenticationFromRequest(ctx *fasthttp.RequestCtx) oauth2.Oauth2ClientAuthentication {

	clientAuthentication := oauth2.Oauth2ClientAuthentication{}

	// If we have an Authorization header with Basic we use it
	authorization := string(ctx.Request.Header.Peek("Authorization"))
	if len(authorization) >= 6 && strings.EqualFold(authorization[:6], "Basic ") {

		// Base 64 decode the client id and secret
		decoded, err := base64.StdEncoding.DecodeString(authorization[6:])

		if err == nil {
			basicAuth := strings.SplitN(string(decoded), ":", 2)

			if len(basicAuth) == 2 {
				id, e1 := url.QueryUnescape(basicAuth[0])
				secret, e2 := url.QueryUnescape(basicAuth[1])
				if e1 != nil || e2 != nil {
					return clientAuthentication
				}
				clientAuthentication.ClientID = id
				clientAuthentication.ClientSecret = secret
				return clientAuthentication
			}
		}
	}

	if authorization != "" {
		return clientAuthentication
	}
	// parse request parameter from application/x-www-form-urlencoded
	body := ctx.PostBody()
	bodyParams, err := url.ParseQuery(string(body))
	if err != nil {
		return clientAuthentication
	}

	clientAuthentication.ClientID = bodyParams.Get("client_id")
	clientAuthentication.ClientSecret = bodyParams.Get("client_secret")

	return clientAuthentication
}

func RenderOauth2ErrorWithoutRedirect(ctx *fasthttp.RequestCtx, errorCode string, errorDescription string) {

	// Set the status code to 400 and the content type to json
	ctx.SetStatusCode(fasthttp.StatusBadRequest)
	if errorCode == oauth2.ErrorInvalidClient && len(ctx.Request.Header.Peek("Authorization")) > 0 {
		ctx.SetStatusCode(fasthttp.StatusUnauthorized)
		ctx.Response.Header.Set("WWW-Authenticate", `Basic realm="token"`)
	}
	ctx.Response.Header.Set("Cache-Control", "no-store")
	ctx.SetContentType("application/json")

	// Build the error response
	errorResponse := oauth2.OAuth2Error{
		Error:            errorCode,
		ErrorDescription: errorDescription,
	}

	// Marshal the error response
	jsonData, err := json.Marshal(errorResponse)
	if err != nil {
		ctx.SetStatusCode(fasthttp.StatusInternalServerError)
		ctx.SetBodyString("Internal server error. Cannot marshal error response")
		return
	}

	// Set the body to the error response
	ctx.SetBody(jsonData)
}

// RenderOauth2Error sends an OAuth2 error response as a redirect
func RenderOauth2Error(ctx *fasthttp.RequestCtx, errorCode string, errorDescription string, oauth2request *model.AuthorizeRequest, trustedRedirectURI string, application *model.Application) {

	if application != nil && application.Settings != nil && application.Settings.OAuth2Settings != nil && application.Settings.OAuth2Settings.ShowErrorPageInsteadOfRedirect {
		RenderOauth2ErrorWithoutRedirect(ctx, errorCode, errorDescription)
		return
	}

	// Get the redirect URI from the parameter to extend with the error parameters
	redirectURI := trustedRedirectURI

	// Build query parameters using url.Values for proper encoding
	params := url.Values{}
	if oauth2request.Issuer != "" {
		params.Set("iss", oauth2request.Issuer)
	}
	params.Add("error", errorCode)
	params.Add("error_description", errorDescription)
	if oauth2request.State != "" {
		params.Add("state", oauth2request.State)
	}

	// Build the redirect URL with encoded parameters
	redirectURL := appendResponse(redirectURI, params.Encode())

	// Set the response headers
	ctx.SetStatusCode(fasthttp.StatusSeeOther)
	ctx.Response.Header.Set("Location", redirectURL)
	ctx.Response.Header.Set("Cache-Control", "no-store")
	ctx.Response.Header.Set("Pragma", "no-cache")
}

func getFlowIdForRequest(queryFlowId string, oauth2request *model.AuthorizeRequest, application *model.Application) (string, string, error) {

	// First check if a flow was specified in the query parameters
	flowId := ""
	acr := ""
	if queryFlowId != "" {
		// Validate that the specified flow is in the allowed flows
		flowAllowed := false
		for _, allowedFlow := range application.AllowedAuthenticationFlows {
			if allowedFlow == queryFlowId {
				flowAllowed = true
				flowId = queryFlowId
				break
			}
		}
		if !flowAllowed {
			return "", "", fmt.Errorf("flow '%s' is not in the allowed authentication flows", queryFlowId)
		}
	}

	// If no flow was specified in query, check the acr mappings for a acr value of the request
	if flowId == "" && application != nil && application.Settings != nil && application.Settings.ArcMapping != nil {
		for _, arcMapping := range application.Settings.ArcMapping {
			for _, acrValue := range oauth2request.AcrValues {
				if arcMapping.Acr == acrValue {
					flowId = arcMapping.Flow
					acr = acrValue
					break
				}
			}
		}
	}

	// if the flow id is not set yet we take the first flow of the allowed flows
	if flowId == "" {
		if len(application.AllowedAuthenticationFlows) == 0 {
			return "", "", fmt.Errorf("no allowed authentication flows")
		}

		flowId = application.AllowedAuthenticationFlows[0]
	}

	return flowId, acr, nil
}

func appendResponse(callback, params string) string {
	if strings.Contains(callback, "?") {
		return callback + "&" + params
	}
	return callback + "?" + params
}
