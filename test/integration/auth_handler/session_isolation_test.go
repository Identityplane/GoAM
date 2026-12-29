package authhandler

import (
	"net/http"
	"os"
	"testing"

	"github.com/Identityplane/GoAM/test/integration"
)

func TestRegistrationPreservesPendingTOTPLogin(t *testing.T) {
	flow, err := os.ReadFile("../../../config/tenants/acme/customers/flows/username-password-totp.yaml")
	if err != nil {
		t.Fatal(err)
	}
	e := integration.SetupIntegrationTest(t, string(flow))
	const login = "/acme/customers/api/v1/test_flow"
	const register = "/acme/customers/api/v1/username-password-register"

	// Two tabs share a cookie but each form submits its own session ID.
	first := e.GET(login).WithQuery("init", "true").Expect().Status(http.StatusOK)
	loginID := first.JSON().Object().HasValue("currentNode", "askUsernamePassword").Value("sessionId").String().Raw()
	second := e.GET(register).WithQuery("init", "true").
		WithCookie("session_id", first.Cookie("session_id").Value().Raw()).Expect().Status(http.StatusOK)
	registerID := second.JSON().Object().Value("sessionId").String().Raw()
	cookie := second.Cookie("session_id").Value().Raw()

	const username = "session-test"
	const password = "Test-Session-123!"
	e.POST(register).WithCookie("session_id", cookie).WithJSON(FlowRequest{
		SessionID: registerID, CurrentNode: "askUsername", Responses: map[string]string{"username": username},
	}).Expect().Status(http.StatusOK).JSON().Object().HasValue("currentNode", "askPassword")
	e.POST(register).WithCookie("session_id", cookie).WithJSON(FlowRequest{
		SessionID: registerID, CurrentNode: "askPassword", Responses: map[string]string{"password": password},
	}).Expect().Status(http.StatusOK).JSON().Object().HasValue("currentNode", "registerSuccess")

	e.POST(login).WithCookie("session_id", cookie).WithJSON(FlowRequest{
		SessionID: loginID, CurrentNode: "askUsernamePassword", Responses: map[string]string{"username": username, "password": password},
	}).Expect().Status(http.StatusOK).JSON().Object().HasValue("currentNode", "createTOTP").
		Value("prompts").Object().Value("totpImageUrl").String().NotEmpty()
}

func TestSessionRejectedOnWrongFlowOrAfterRestart(t *testing.T) {
	e := integration.SetupIntegrationTest(t, "")
	const register = "/acme/customers/api/v1/username-password-register"
	first := e.GET(register).WithQuery("init", "true").Expect().Status(http.StatusOK)
	request := FlowRequest{
		SessionID:   first.JSON().Object().Value("sessionId").String().Raw(),
		CurrentNode: "askUsername",
		Responses:   map[string]string{"username": "session-test"},
	}
	expectInvalid := func(route string) {
		t.Helper()
		e.POST(route).WithJSON(request).Expect().Status(http.StatusBadRequest).
			JSON().Object().Value("error").Object().HasValue("error", "INVALID_IDS")
	}
	expectInvalid("/acme/customers/api/v1/login")
	e.GET(register).WithQuery("init", "true").WithCookie("session_id", first.Cookie("session_id").Value().Raw()).
		Expect().Status(http.StatusOK)
	expectInvalid(register)
}
