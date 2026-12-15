# GoAM as an OpenID Provider

From the repository root, run the HTTP integration demo against its isolated test realm.

```sh
go test -count=1 -v ./test/integration/oauth2 -run '^TestOAuth2(AuthCodeConfidential|PKCE)_E2E$'
```

The clients complete authorization code exchanges and obtain tokens. The confidential client also requests user information.
