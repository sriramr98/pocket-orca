package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHelperAuthAndEndpoints(t *testing.T) {
	t.Parallel()

	signedIn := true
	handler := newHandler("secret-tok", "orca-ide", func(_ context.Context, _ string, args ...string) (string, error) {
		if len(args) >= 2 && args[0] == "auth" && args[1] == "status" {
			if !signedIn {
				return `{"signedIn":false}`, errors.New("exit 1")
			}
			return `{"signedIn":true}`, nil
		}
		if len(args) >= 1 && args[0] == "pair" {
			return `{"ok":true,"result":{"pairingUrl":"orca://pair?code=mobile-123"}}`, nil
		}
		return "", errors.New("unexpected command")
	})

	srv := httptest.NewServer(handler)
	defer srv.Close()

	// Unauthorized returns 401.
	resp, err := srv.Client().Get(srv.URL + "/relay/status")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}

	// Authorized GET /relay/status returns signed_in=true.
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/relay/status", nil)
	req.Header.Set("Authorization", "Bearer secret-tok")
	resp, err = srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var statusBody struct {
		SignedIn bool `json:"signed_in"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&statusBody); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !statusBody.SignedIn {
		t.Fatalf("expected 200 signed_in=true, got %d %+v", resp.StatusCode, statusBody)
	}

	// Authorized POST /pair/mobile returns pairing_url.
	pairReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/pair/mobile", nil)
	pairReq.Header.Set("Authorization", "Bearer secret-tok")
	pairResp, err := srv.Client().Do(pairReq)
	if err != nil {
		t.Fatal(err)
	}
	var pairBody struct {
		PairingURL string `json:"pairing_url"`
	}
	if err := json.NewDecoder(pairResp.Body).Decode(&pairBody); err != nil {
		t.Fatal(err)
	}
	_ = pairResp.Body.Close()
	if pairResp.StatusCode != http.StatusOK || pairBody.PairingURL != "orca://pair?code=mobile-123" {
		t.Fatalf("expected pairing_url, got %d %+v", pairResp.StatusCode, pairBody)
	}
}

func TestExtractPairingURLHandlesNestedResultWithLeadingText(t *testing.T) {
	t.Parallel()

	raw := "Connecting...\n" + `{"ok":true,"result":{"available":true,"pairingUrl":"orca://pair?code=nested-456","qr":"BIG_QR"}}`
	if got := extractPairingURL(raw); got != "orca://pair?code=nested-456" {
		t.Fatalf("extractPairingURL = %q, want %q", got, "orca://pair?code=nested-456")
	}
}
