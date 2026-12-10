package pairing_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hosted-orca/cli/pairing"
)

func TestNewSecretProducesURLSafeSecretAndSHA256HexHash(t *testing.T) {
	t.Parallel()

	secret1, hash1, err := pairing.NewSecret()
	if err != nil {
		t.Fatalf("NewSecret error: %v", err)
	}
	secret2, _, err := pairing.NewSecret()
	if err != nil {
		t.Fatalf("second NewSecret error: %v", err)
	}

	if len(secret1) < 32 {
		t.Fatalf("expected secret length >= 32, got %d", len(secret1))
	}
	if secret1 == secret2 {
		t.Fatalf("expected unique secrets")
	}

	sum := sha256.Sum256([]byte(secret1))
	wantHash := hex.EncodeToString(sum[:])
	if hash1 != wantHash {
		t.Fatalf("expected hash %q, got %q", wantHash, hash1)
	}
}

func TestFormatPayloadMatchesLifecycleAppContract(t *testing.T) {
	t.Parallel()

	payload, err := pairing.FormatPayload("https://orca-ctrl.fly.dev/", "secret-123")
	if err != nil {
		t.Fatalf("FormatPayload error: %v", err)
	}

	var decoded map[string]string
	if err := json.Unmarshal([]byte(payload), &decoded); err != nil {
		t.Fatalf("decode JSON payload: %v", err)
	}
	if decoded["url"] != "https://orca-ctrl.fly.dev" {
		t.Fatalf("expected normalized url %q, got %q", "https://orca-ctrl.fly.dev", decoded["url"])
	}
	if decoded["code"] != "secret-123" {
		t.Fatalf("expected code %q, got %q", "secret-123", decoded["code"])
	}
}

func TestFormatPayloadRejectsInvalidInputs(t *testing.T) {
	t.Parallel()

	if _, err := pairing.FormatPayload("ftp://bad.example.com", "code"); err == nil {
		t.Fatalf("expected error for non-http URL")
	}
	if _, err := pairing.FormatPayload("https://orca-ctrl.fly.dev", ""); err == nil {
		t.Fatalf("expected error for empty pairing code")
	}
}

func TestRenderTerminalQRProducesCompactBlockArt(t *testing.T) {
	t.Parallel()

	shortArt, err := pairing.RenderTerminalQR(`{"url":"https://orca-ctrl.fly.dev","code":"secret-123"}`)
	if err != nil {
		t.Fatalf("RenderTerminalQR short error: %v", err)
	}
	if strings.TrimSpace(shortArt) == "" {
		t.Fatalf("expected non-empty QR output")
	}
	if !strings.Contains(shortArt, "\n") {
		t.Fatalf("expected multiline QR output")
	}

	longPayload := "orca://pair?code=" + strings.Repeat("a", 283)
	longArt, err := pairing.RenderTerminalQR(longPayload)
	if err != nil {
		t.Fatalf("RenderTerminalQR long error: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(longArt, "\n"), "\n")
	if len(lines) > 32 {
		t.Fatalf("expected compact QR <= 32 lines for 300-byte payload, got %d", len(lines))
	}
}
