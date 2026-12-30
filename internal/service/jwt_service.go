package service

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/Identityplane/GoAM/pkg/db"
	"github.com/Identityplane/GoAM/pkg/model"
	services_interface "github.com/Identityplane/GoAM/pkg/services"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/google/uuid"
)

// jwtServiceImpl implements JWTService
type jwtServiceImpl struct {
	signingKeyDB db.SigningKeyDB
	mu           sync.Mutex
}

// NewJWTService creates a new JWTService instance
func NewJWTService(signingKeyDB db.SigningKeyDB) services_interface.JWTService {
	return &jwtServiceImpl{
		signingKeyDB: signingKeyDB,
	}
}

// Older EC records use EC256 as the database label, while the JWK uses ES256.
func signingAlgorithm(alg string) string {
	switch alg {
	case "":
		return "RS256"
	case "EC256":
		return "ES256"
	default:
		return alg
	}
}

func (s *jwtServiceImpl) ensureKeyExists(ctx context.Context, tenant, realm string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys, err := s.signingKeyDB.ListActiveSigningKeys(ctx, tenant, realm)
	if err != nil {
		return err
	}
	for _, alg := range []string{"RS256", "ES256"} {
		found := false
		for _, key := range keys {
			if signingAlgorithm(key.Algorithm) == alg {
				found = true
				break
			}
		}
		if !found {
			if err := s.createKey(ctx, tenant, realm, alg); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *jwtServiceImpl) createKey(ctx context.Context, tenant, realm, alg string) error {
	var private any
	var err error
	switch alg {
	case "RS256":
		private, err = rsa.GenerateKey(rand.Reader, 2048)
	case "ES256":
		private, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	default:
		return fmt.Errorf("unsupported signing algorithm")
	}
	if err != nil {
		return err
	}
	key := jose.JSONWebKey{Key: private, KeyID: uuid.NewString(), Algorithm: alg, Use: "sig"}
	material, err := json.Marshal(key)
	if err != nil {
		return err
	}
	public, err := json.Marshal(key.Public())
	if err != nil {
		return err
	}
	return s.signingKeyDB.CreateSigningKey(ctx, model.SigningKey{Tenant: tenant, Realm: realm, Kid: key.KeyID, Active: true,
		Algorithm: alg, Implementation: "plain", SigningKeyMaterial: string(material), PublicKeyJWK: string(public), Created: time.Now()})
}

// LoadPublicKeys returns the JWKS for a given tenant and realm
func (s *jwtServiceImpl) LoadPublicKeys(tenant, realm string) (string, error) {
	// Ensure we have a key
	if err := s.ensureKeyExists(context.Background(), tenant, realm); err != nil {
		return "", fmt.Errorf("failed to ensure key exists: %w", err)
	}

	// Get all keys for this tenant/realm, including disabled ones
	keys, err := s.signingKeyDB.ListSigningKeys(context.Background(), tenant, realm)
	if err != nil {
		return "", fmt.Errorf("failed to list keys: %w", err)
	}

	// Create a JWKS set with all keys
	var jwksKeys []interface{}
	for _, key := range keys {
		// Parse the public key JSON
		var keyMap map[string]interface{}
		if err := json.Unmarshal([]byte(key.PublicKeyJWK), &keyMap); err != nil {
			return "", fmt.Errorf("failed to parse public key JSON: %w", err)
		}
		jwksKeys = append(jwksKeys, keyMap)
	}

	// Create the JWKS set
	jwks := map[string]interface{}{
		"keys": jwksKeys,
	}

	// Marshal the JWKS set to JSON
	jwksJSON, err := json.MarshalIndent(jwks, "", "  ")
	if err != nil {
		return "", fmt.Errorf("failed to marshal JWKS: %w", err)
	}

	return string(jwksJSON), nil
}

// getActiveSigningKey returns an active signing key for the given tenant and realm
func (s *jwtServiceImpl) GetActiveSigningKey(ctx context.Context, tenant, realm string) (*model.SigningKey, error) {
	// Get an active key for this tenant/realm
	keys, err := s.signingKeyDB.ListActiveSigningKeys(ctx, tenant, realm)
	if err != nil {
		return nil, fmt.Errorf("failed to list active keys: %w", err)
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("no active keys found")
	}

	// Use the first active key
	return &keys[0], nil
}

func (s *jwtServiceImpl) SignJWT(tenant, realm string, claims map[string]interface{}) (string, error) {
	return s.SignIDToken(tenant, realm, "RS256", claims)
}

func (s *jwtServiceImpl) SignIDToken(tenant, realm, algorithm string, claims map[string]interface{}) (string, error) {
	alg := signingAlgorithm(algorithm)
	if alg != "RS256" && alg != "ES256" {
		return "", fmt.Errorf("unsupported ID token algorithm")
	}
	ctx := context.Background()
	if err := s.ensureKeyExists(ctx, tenant, realm); err != nil {
		return "", err
	}
	keys, err := s.signingKeyDB.ListActiveSigningKeys(ctx, tenant, realm)
	if err != nil {
		return "", err
	}
	for _, k := range keys {
		if signingAlgorithm(k.Algorithm) != alg {
			continue
		}
		var key jose.JSONWebKey
		if err = json.Unmarshal([]byte(k.SigningKeyMaterial), &key); err != nil {
			return "", err
		}
		if key.Algorithm != alg || key.KeyID != k.Kid || key.IsPublic() {
			return "", fmt.Errorf("invalid signing key")
		}
		signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.SignatureAlgorithm(alg), Key: key}, (&jose.SignerOptions{}).WithType("JWT"))
		if err != nil {
			return "", err
		}
		return jwt.Signed(signer).Claims(claims).Serialize()
	}
	return "", fmt.Errorf("no signing key for %s", alg)
}

// GenerateKey generates a new key for a tenant/realm
func (s *jwtServiceImpl) GenerateKey(tenant, realm string) error {
	return s.ensureKeyExists(context.Background(), tenant, realm)
}

// RotateKey generates a new key and disables the old one
func (s *jwtServiceImpl) RotateKey(tenant, realm string) error {
	ctx := context.Background()
	s.mu.Lock()
	defer s.mu.Unlock()
	keys, err := s.signingKeyDB.ListActiveSigningKeys(ctx, tenant, realm)
	if err != nil {
		return fmt.Errorf("failed to list active keys: %w", err)
	}

	// Publish replacements before retiring the old keys. Retain public keys for outstanding tokens.
	for _, alg := range []string{"RS256", "ES256"} {
		if err := s.createKey(ctx, tenant, realm, alg); err != nil {
			return err
		}
	}
	for _, key := range keys {
		if err := s.signingKeyDB.DisableSigningKey(ctx, tenant, realm, key.Kid); err != nil {
			return fmt.Errorf("failed to disable key %s: %w", key.Kid, err)
		}
	}

	return nil
}
