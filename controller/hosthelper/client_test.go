package hosthelper

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientRelayStatusAndMobilePairing(t *testing.T) {
	t.Parallel()

	var calls []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer helper-secret" {
			t.Fatalf("expected bearer token, got %q", got)
		}
		if got := r.Header.Get("Accept"); got != "application/json" {
			t.Fatalf("expected Accept application/json, got %q", got)
		}
		calls = append(calls, r.Method+" "+r.URL.Path)

		switch r.Method + " " + r.URL.Path {
		case "GET /relay/status":
			_ = json.NewEncoder(w).Encode(RelayStatus{SignedIn: true})
		case "POST /pair/mobile":
			_ = json.NewEncoder(w).Encode(MobilePairingOffer{PairingURL: "orca://pair?code=123"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	client := NewClient("orca-host-app", "helper-secret", ts.URL)

	relay, err := client.RelayStatus(context.Background(), "mach-1")
	if err != nil {
		t.Fatalf("RelayStatus error: %v", err)
	}
	if !relay.SignedIn {
		t.Fatal("expected SignedIn=true")
	}

	offer, err := client.CreateMobilePairing(context.Background(), "mach-1")
	if err != nil {
		t.Fatalf("CreateMobilePairing error: %v", err)
	}
	if offer.PairingURL != "orca://pair?code=123" {
		t.Fatalf("unexpected pairing URL %q", offer.PairingURL)
	}

	if len(calls) != 2 || calls[0] != "GET /relay/status" || calls[1] != "POST /pair/mobile" {
		t.Fatalf("unexpected calls: %v", calls)
	}
}

func TestClientReturnsErrorOnNon2xxAndBuilds6PNEndpoint(t *testing.T) {
	t.Parallel()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer ts.Close()

	client := NewClient("orca-host-app", "helper-secret", ts.URL)
	if _, err := client.RelayStatus(context.Background(), "mach-1"); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("expected HTTP 502 error, got %v", err)
	}

	defaultClient := NewClient("mydev-host", "tok", "")
	got := defaultClient.endpoint("mach-9", "/relay/status")
	want := "http://mach-9.vm.mydev-host.internal:7070/relay/status"
	if got != want {
		t.Fatalf("endpoint() = %q, want %q", got, want)
	}
}
