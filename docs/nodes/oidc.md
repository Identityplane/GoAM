# OIDC federated login

The `genericOIDCLogin` node signs a user in with an external OpenID Provider
through the authorization code flow. It discovers the provider's endpoints
and signing keys from the configured issuer. The provider must support
signed ID tokens, nonce and UserInfo.

## Configuration

| Node setting | Behavior |
| --- | --- |
| `issuer` | Required. Use the provider's exact issuer URL, including any trailing slash. |
| `client_id` and `client_secret` | Credentials registered for this GoAM relying party. |
| `redirect_uri` | Defaults to the flow's Auth UI callback. Register this exact URL at the provider. |
| `scope` | Space-separated scopes. Defaults to `openid profile email`. GoAM always includes `openid`. |
| `clock_skew_seconds` | Tolerance for future issuance and validity start times. Defaults to 60, accepts 0 through 300. Expiration remains strict. |
| `trusted_audiences` | Space-separated additional audiences permitted alongside the client ID. Defaults to none. For multiple audiences, the authorized party must be the client ID. |

If the node uses a `config_prefix`, apply it to the setting names in the flow
or realm. See the [two-provider example](../../config/tenants/acme/customers/flows/oidc-federation.yaml)
and the [isolated conformance flow](../../conformance/rp/tenants/oidcconformancetest/customers/flows/basic-rp.yaml).

## Login decisions

GoAM generates state, a nonce and an S256 PKCE verifier for each login.
It binds the transaction to the client, callback and issuer. Before exchanging
the code, GoAM checks state and any returned `iss`. It requires `iss` when
the provider advertises RFC 9207 or the flow has multiple issuers. Providers
without this feature need separate single-issuer flows with distinct registered
callbacks. Restart logins that began before the update.

GoAM verifies the ID token
signature against the provider's public keys. It checks issuer, subject,
audience, authorized party, timestamps, nonce and the access token hash
when supplied. Invalid tokens stop the flow before UserInfo.

GoAM uses the verified issuer and subject to find the local account only
after the UserInfo subject matches. Existing users follow
`oidc_existing_user`. New users follow `oidc_new_user` and can be persisted
through a `createUser` node.

Route `oidc_failure` to a failure result or an explicit retry. Check existing
stored flows when upgrading, particularly older copies of the ACME demo
that mapped failure to a success result.
