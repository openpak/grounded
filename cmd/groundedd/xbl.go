package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

var (
	errXBLMissing = errors.New("missing authorization header")
	errXBLInvalid = errors.New("invalid or expired xsts token")
	errXBLLocked  = errors.New("account unavailable")
)

// XBLIdentity is the verified Xbox Live caller returned by openpak/xbl's
// POST /internal/v1/xsts/verify endpoint.
type XBLIdentity struct {
	AccountID    string `json:"account_id"`
	XUID         string `json:"xuid"`
	Gamertag     string `json:"gamertag"`
	TitleID      string `json:"title_id"`
	RelyingParty string `json:"relying_party"`
}

// XBLVerifier validates XBL3.0 Authorization headers.
type XBLVerifier interface {
	Verify(ctx context.Context, authHeader string) (XBLIdentity, error)
}

type xblHTTPVerifier struct {
	baseURL string
	key     string
	client  *http.Client
}

func newXBLVerifier(baseURL, key string) XBLVerifier {
	return &xblHTTPVerifier{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		key:     strings.TrimSpace(key),
		client:  &http.Client{Timeout: 5 * time.Second},
	}
}

func (v *xblHTTPVerifier) Verify(ctx context.Context, authHeader string) (XBLIdentity, error) {
	authHeader = strings.TrimSpace(authHeader)
	if authHeader == "" {
		return XBLIdentity{}, errXBLMissing
	}
	if v.baseURL == "" || v.key == "" {
		return XBLIdentity{}, errors.New("xbl verifier not configured")
	}
	payload, _ := json.Marshal(map[string]string{"authorization": authHeader})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.baseURL+"/internal/v1/xsts/verify", bytes.NewReader(payload))
	if err != nil {
		return XBLIdentity{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Key", v.key)

	resp, err := v.client.Do(req)
	if err != nil {
		return XBLIdentity{}, fmt.Errorf("xbl verify request: %w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		var id XBLIdentity
		if err := json.NewDecoder(resp.Body).Decode(&id); err != nil {
			return XBLIdentity{}, fmt.Errorf("xbl verify decode: %w", err)
		}
		if id.AccountID == "" || id.XUID == "" {
			return XBLIdentity{}, errXBLInvalid
		}
		return id, nil
	case http.StatusUnauthorized, http.StatusBadRequest:
		return XBLIdentity{}, errXBLInvalid
	case http.StatusForbidden:
		return XBLIdentity{}, errXBLLocked
	default:
		return XBLIdentity{}, fmt.Errorf("xbl verify unexpected status %d", resp.StatusCode)
	}
}
