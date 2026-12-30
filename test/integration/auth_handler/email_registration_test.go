package authhandler

import (
	"net/http"
	"os"
	"testing"

	"github.com/Identityplane/GoAM/test/integration"
)

func TestCustomerEmailRegistration(t *testing.T) {
	flow, err := os.ReadFile("../../../config/tenants/acme/customers/flows/email-password-register.yaml")
	if err != nil {
		t.Fatal(err)
	}
	e := integration.SetupIntegrationTest(t, string(flow))
	const route = "/acme/customers/api/v1/test_flow"
	for _, duplicate := range []bool{false, true} {
		start := e.GET(route).WithHeader("Accept", "application/json").Expect().
			Status(http.StatusOK).JSON().Object()
		start.HasValue("currentNode", "askEmail")
		session := start.Value("sessionId").String().Raw()
		response := e.POST(route).WithJSON(FlowRequest{
			SessionID: session, CurrentNode: "askEmail",
			Responses: map[string]string{"email": "customer@example.com"},
		}).Expect().Status(http.StatusOK).JSON().Object()
		if duplicate {
			response.HasValue("currentNode", "askEmail")
			continue
		}
		response.HasValue("currentNode", "askPassword")
		e.POST(route).WithJSON(FlowRequest{
			SessionID: session, CurrentNode: "askPassword",
			Responses: map[string]string{"password": "customer-example-password"},
		}).Expect().Status(http.StatusOK).JSON().Object().HasValue("currentNode", "successResult")
	}
}
