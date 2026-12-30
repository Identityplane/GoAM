package node_oidc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/stretchr/testify/require"
)

func TestSigningKeyRotation(t *testing.T) {
	first, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	second, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		key := first
		if requests.Add(1) > 1 {
			key = second
		}
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &key.PublicKey, Use: "sig"},
		}})
	}))
	defer server.Close()

	ctx := context.Background()
	provider := (&oidc.ProviderConfig{
		IssuerURL: server.URL, JWKSURL: server.URL, Algorithms: []string{oidc.ES256},
	}).NewProvider(ctx)
	verifier := provider.VerifierContext(oidc.ClientContext(ctx, jwksClient), &oidc.Config{ClientID: "rp"})
	claims := map[string]any{
		"iss": server.URL, "sub": "subject", "aud": "rp",
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix(),
	}
	for _, key := range []*ecdsa.PrivateKey{first, second} {
		_, err = verifier.Verify(ctx, signIDToken(t, key, claims))
		require.NoError(t, err)
	}
	require.EqualValues(t, 2, requests.Load())
}

func TestNoUsableSigningKey(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	pub := jose.JSONWebKey{Key: &key.PublicKey}
	publicJSON, err := json.Marshal(pub)
	require.NoError(t, err)
	var wrongOps map[string]any
	require.NoError(t, json.Unmarshal(publicJSON, &wrongOps))
	wrongOps["key_ops"] = []string{"encrypt"}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"keys": []any{
			jose.JSONWebKey{Key: &key.PublicKey, Use: "enc"},
			wrongOps,
			map[string]string{"kty": "unknown"},
		}})
	}))
	defer server.Close()

	_, err = jwksClient.Get(server.URL)
	require.ErrorContains(t, err, "no usable public signing keys")
}
