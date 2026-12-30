package node_oidc

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Verify the signed identity before using the access token or looking up a user.
func verifyIDToken(ctx context.Context, provider *oidc.Provider, token *oauth2.Token, issuer, clientID, nonce string, config map[string]string) (*oidc.IDToken, error) {
	raw, ok := token.Extra("id_token").(string)
	if !ok || raw == "" {
		return nil, fmt.Errorf("missing ID token")
	}

	// go-oidc restricts discovery algorithms to its asymmetric allowlist and
	// refreshes the provider's JWKS on a key miss. It also checks aud and exp.
	verifier := provider.VerifierContext(oidc.ClientContext(ctx, jwksClient), &oidc.Config{ClientID: clientID})
	id, err := verifier.Verify(ctx, raw)
	if err != nil {
		// Do not put provider responses, tokens or untrusted claims in session errors.
		return nil, fmt.Errorf("ID token verification failed")
	}
	// Require an exact issuer match even for provider-specific aliases.
	if id.Issuer != issuer || id.Subject == "" {
		return nil, fmt.Errorf("invalid ID token issuer or subject")
	}
	if nonce == "" || id.Nonce != nonce {
		return nil, fmt.Errorf("invalid ID token nonce")
	}
	if id.AccessTokenHash != "" && id.VerifyAccessToken(token.AccessToken) != nil {
		return nil, fmt.Errorf("invalid ID token access token hash")
	}

	var claims struct {
		AuthorizedParty *string `json:"azp"`
		NotBefore       *int64  `json:"nbf"`
	}
	if err := id.Claims(&claims); err != nil {
		return nil, fmt.Errorf("invalid ID token claims")
	}
	if claims.AuthorizedParty != nil && *claims.AuthorizedParty != clientID {
		return nil, fmt.Errorf("invalid ID token authorized party")
	}
	if len(id.Audience) > 1 {
		if claims.AuthorizedParty == nil {
			return nil, fmt.Errorf("missing ID token authorized party")
		}
		trusted := strings.Fields(config[CONFIG_TRUSTED_AUDIENCES])
		for _, aud := range id.Audience {
			if aud != clientID && !slices.Contains(trusted, aud) {
				return nil, fmt.Errorf("untrusted ID token audience")
			}
		}
	}

	skew := time.Minute
	if value := config[CONFIG_CLOCK_SKEW]; value != "" {
		seconds, err := strconv.Atoi(value)
		if err != nil || seconds < 0 || seconds > 300 {
			return nil, fmt.Errorf("invalid OIDC clock skew")
		}
		skew = time.Duration(seconds) * time.Second
	}
	// Keep expiration strict. Only tolerate a provider clock slightly ahead.
	latest := time.Now().Add(skew)
	if id.IssuedAt.IsZero() || id.IssuedAt.After(latest) || !id.IssuedAt.Before(id.Expiry) {
		return nil, fmt.Errorf("invalid ID token issuance time")
	}
	if claims.NotBefore != nil && time.Unix(*claims.NotBefore, 0).After(latest) {
		return nil, fmt.Errorf("ID token not yet valid")
	}
	return id, nil
}
