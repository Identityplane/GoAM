# Basic OpenID Provider tests on OrbStack

Open the [test plans](https://goam.localhost:8443/plans.html) on the Mac running OrbStack.
The suite uses its development identity `DEVMODE@developer.com` automatically.
If a GoAM login page asks for a user ID, enter `goam-conformance`. The
[provider's mock flow](../config/tenants/oidcconformancetest/customers/flows/mock_success.yaml)
uses a test account and requires no password. Both local sites use the suite's
self-signed development certificate. The browser may warn on each hostname.

## Run

Start with the existing GoAM Helm release in the `goam` namespace of the
`orbstack` context. This setup uses Docker Compose v2 with inline Dockerfiles,
kubectl, and the chart's PostgreSQL service. From the repository root run

```sh
./conformance/basic.sh
```

For one module, run `./conformance/basic.sh --module oidcc-server`.
Run one job at a time. A second test using the same alias interrupts the first.
The runner prints a local plan link, module IDs and result counts. Its exit
status is nonzero for failures, interruptions or unfinished modules. Open the
plan to inspect warnings and review screenshots.

To run interactively, open a test in the plan after automation finishes and
follow the authorization link. To create a new plan, choose the Basic OP
authorization server profile, discovery and static clients. Paste the
[fixture JSON](../config/tenants/oidcconformancetest/testplan.json) and use
the alias `goam-basic`. The callback is
`https://goam.localhost:8443/test/a/goam-basic/callback`.

## Local configuration

The [official suite](https://gitlab.com/openid/conformance-suite) runs with
MongoDB and Chromium on a private Compose network. Nginx publishes ports 8443
and 8444 on IPv4 loopback. It routes [provider discovery](https://provider.goam.localhost:8443/oidcconformancetest/customers/oauth2/.well-known/openid-configuration)
and the fixture's authentication requests to `goam.goam.svc.cluster.local`.
The two local hostnames resolve to nginx inside the network. The automated
browser only follows requests to these two HTTPS origins. Initial builds
download images and Python packages. No public tunnel or hosted certification
account is required.

[Fixture setup](fixture.sql) configures the existing `oidcconformancetest/customers`
realm for automated and manual use. It sets an empty base URL to the local
issuer so discovery and ID tokens agree, and migrates the two stock clients'
legacy callback prefixes to the GoAM hostname. Custom endpoints abort the
transaction. These settings persist after the run and affect other clients
using this test realm. The script preserves the fixture's prefix matching
behavior so the suite can measure it.

The runner starts a fresh browser context per module and keeps cookies across
requests in the same module. When a module asks for evidence of a second login,
the runner attaches a screenshot of the actual prompt to the local suite.
If a requested error page does not appear, the runner stops the pending module
and reports the suite result or a manual step. Results and screenshots stay
in the local MongoDB volume. Treat the logs as sensitive test data.

To stop the suite while keeping its results, run

```sh
docker --context orbstack compose -f conformance/compose.yaml stop
```

Use `docker --context orbstack compose -f conformance/compose.yaml up -d` to
reopen it with the stored results.
