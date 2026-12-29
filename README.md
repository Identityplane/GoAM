[![CI](https://github.com/Identityplane/GoAM/actions/workflows/ci.yml/badge.svg)](https://github.com/Identityplane/GoAM/actions/workflows/ci.yml)
[![CD](https://github.com/Identityplane/GoAM/actions/workflows/cd.yml/badge.svg)](https://github.com/Identityplane/GoAM/actions/workflows/cd.yml)
[![Go Report Card](https://goreportcard.com/badge/github.com/Identityplane/GoAM)](https://goreportcard.com/report/github.com/Identityplane/GoAM)

# GoAM: Flexible and High-Performance Identity Access Management

GoAM is a modern, high-performance Identity and Access Management system written in Go. It is designed to provide flexibility and scalability for managing authentication and authorization flows. It represents login and registration flows as **graphs**, enabling highly customizable and dynamic user journeys.

![Example Login Graph](./docs/images/example_login.png)

---

**OAuth2 / OIDC Support:**
GoAM is compliant with the OIDC basic-certification-test-plan. The following features are supported:
- AuthCode Flow
- AuthCode with PKCE Flow
- Access Token
- Refresh Token
- Client Authentication (client_secret_basic, client_secret_post)
- Userinfo Endpoint (post-header, post-body)
- Scopes with email, profile, others can be implemented
- OIDC Prompt (login, none)
- OIDC max-age
- OIDC acr_values

We are implementing **OAuth2.1** which comes with the following changes to OAuth2.
- Redirect URIs exact string matching
- One-time-use refresh tokens


## Key Features

- **Graph-Based Flows**: Define login and registration flows as graphs, allowing for complex, multi-step processes.
- **Customizable Nodes**: Each step in the graph is a node, which can be customized to handle specific logic, prompts, or conditions.
- **Performance**: Built with Go and `fasthttp` for maximum performance and low latency. Login journeys can be optimized to enable thousands of logins per second.
- **Multitenancy**: Support for multiple tenants with isolated realms per tenant. Each tenant can have multiple realms for different user populations (e.g. customers, staff).
- **Extensibility**: Easily add custom nodes, flows, and integrations to meet your specific requirements.
- **Customization**: Serve static assets like CSS and JavaScript for theming and customization.


Supported Login Features:
- Captcha
- Remember this device
- Email
- GitHub Login
- OIDC Federated Login
- Multiple Login Options on 1 page
- WebAuthN (Passkeys)
- Password
- Login with Telegram
- TOTP
- Username
- Yubikey OTP
- Email OTP

GoAM is designed to be extended so you can implement your own login steps as simple nodes in the login graph.

---

## Example Login Flow
Below is an example of a **username-password authentication flow** represented as a graph. The graph structure allows endless possibilities - from simple password login to complex flows combining multiple auth methods (OIDC, LDAP, Social, MFA), risk scoring, consent collection, and audit logging. New authentication methods and business logic can be easily added as custom nodes.

![Example Login Graph](./docs/images/example_graph.png)

This flow includes:
1. **Ask Username**: Prompt the user for their username.
2. **Check if they have a passkey**: Lookup the database if a passkey is registered
3. **Validate Credentials**: Validate the passkeys or check the username and password against the database.
4. **Success/Failure**: Redirect the user based on the validation result.

---

## Getting Started

Install Go 1.24.2 or later (see [go.mod](go.mod)). From a terminal, clone
the repository and start the API with the supplied development configuration.

```bash
git clone https://github.com/Identityplane/GoAM.git
cd GoAM
go run ./cmd --config goam.yaml
```

Check [server readiness](http://localhost:8081/readyz) in your browser.
The development configuration disables admin authentication. Use it only
on a trusted local machine. To build a standalone executable, run
`make build` and start it with `./bin/goam --config goam.yaml`.

### Run the login UI

Open a second terminal in the repository root. The UI Docker build uses
Node.js 20 and pnpm 10.33.4. Use the same versions for local development.

```bash
cd auth-ui
pnpm install --frozen-lockfile
pnpm run dev
```

The UI listens on port 4000. Open the [ACME customer login](http://localhost:8081/acme/customers/authui/login?debug)
through the API so requests use the correct tenant and realm.

### Build and deploy locally with OrbStack

The Docker build targets switch the Docker context to `orbstack`.
For a standalone API container, run `make docker` followed by `make docker-run`.
The container uses port 8080 and does not include the local `goam.yaml`.

To run both the API and login UI on OrbStack Kubernetes, install Helm and
kubectl. Confirm that the current Kubernetes context is your local cluster
before deploying.

```bash
kubectl config current-context
make docker-all
make helm-deploy
```

These targets build `goam:latest` and `goam-authui:latest`, install or upgrade
the [Helm chart](helm/goam), then restart both deployments and wait for them
to roll out.

## Database Setup

The supplied `goam.yaml` uses SQLite and enables `run_db_migrations`.
When started from the repository root, GoAM creates `goiam.db` there and
applies pending migrations on startup. No manual SQL import is needed.

For PostgreSQL, set `GOAM_DB` to a connection string starting with
`postgres://`. It overrides the `db` setting. To enable startup migrations
without the development configuration, set `GOAM_RUN_DB_MIGRATIONS=true`.

Migration files live in the [SQLite](internal/db/sqlite_adapter/migrations)
and [PostgreSQL](internal/db/postgres_adapter/migrations) adapter directories.

## Running Tests

Run these commands from the repository root. The full suite uses Docker
to start temporary PostgreSQL and Mailpit containers. If Testcontainers
cannot find Docker on OrbStack, set these variables in your test shell
before running `make test-all`.

```bash
export DOCKER_HOST="$(docker context inspect orbstack --format '{{.Endpoints.docker.Host}}')"
export TESTCONTAINERS_DOCKER_SOCKET_OVERRIDE=/var/run/docker.sock
```

```bash
make test      # Short Go test suite
make test-all  # Full suite, including integration tests
```

## Project Structure

- **`/cmd`**: Entry point for the application.
- **`/internal/auth/graph`**: Core logic for graph-based flows.
- **`/internal/web`**: Web server and handlers.
- **`/config`**: Configuration files for flows and templates.
- **`/test`**: Unit and integration tests.

---

## Example Flow Configuration

Flows are defined in YAML files under the `config/flows` directory. Below is an example of a username-password authentication flow:

```yaml
name: username_password_auth
route: /loginUsernamePw
start: init
nodes:
  init:
    use: init
    next:
      start: askUsername

  askUsername:
    use: askUsername
    next:
      submitted: askPassword
    custom_config:
      message: Please login to your account
      showRegisterLink: true

  askPassword:
    use: askPassword
    next:
      submitted: validatePassword
    custom_config:
      message: Please login to your account

  validatePassword:
    use: validatePassword
    next:
      success: authSuccess
      fail: askPassword
      locked: authFailure

  authSuccess:
    use: successResult
    custom_config:
      message: Login successful!

  authFailure:
    use: failureResult
    custom_config:
      message: Invalid credentials or account locked.
```

---

## OIDC Conformance

We are using the OIDC conformance test suite to validate spec conformance. The test logs can be found at: `test/oidc-conformance/logs` 


![Conformance Log](test/oidc-conformance/logs/Screenshot.png)

## Contact

For questions or support, please reach out to [gianluca@identityplane.com](mailto:[gianluca@identityplane.com).
