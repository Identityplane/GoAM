package node_oidc

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// Only the verifier uses this client. In a mixed JWKS, a single unknown
// curve or key type can otherwise prevent go-oidc from loading any keys.
// RFC 7517 section 5 allows ignoring individual unusable keys.
var jwksClient = &http.Client{Transport: signingKeyTransport{}, Timeout: 10 * time.Second}

type signingKeyTransport struct{}

func (signingKeyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		return resp, err
	}
	defer resp.Body.Close()
	const limit = 1 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(body) > limit {
		return nil, errors.New("cannot read provider JWKS")
	}
	var set struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := json.Unmarshal(body, &set); err != nil {
		return nil, err
	}
	set.Keys = slices.DeleteFunc(set.Keys, func(raw json.RawMessage) bool {
		var key jose.JSONWebKey
		if err := json.Unmarshal(raw, &key); err != nil || !key.IsPublic() || !key.Valid() {
			return true
		}
		var usage struct {
			Ops []string `json:"key_ops"`
		}
		return (key.Use != "" && key.Use != "sig") || json.Unmarshal(raw, &usage) != nil ||
			(usage.Ops != nil && !slices.Contains(usage.Ops, "verify"))
	})
	if len(set.Keys) == 0 {
		return nil, errors.New("no usable public signing keys in provider JWKS")
	}
	body, err = json.Marshal(set)
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	resp.Header.Del("Content-Length")
	return resp, nil
}
