package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hosted-orca/controller/hostprovider"
	"github.com/hosted-orca/controller/store"
)

func TestStoreExchangePairingSecretPersistsSessionAcrossReload(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.SetPairingSecret("one-time-secret-123"); err != nil {
		t.Fatalf("set pairing secret: %v", err)
	}

	token, err := st.ExchangePairingSecret("one-time-secret-123")
	if err != nil {
		t.Fatalf("exchange pairing secret: %v", err)
	}
	if token == "" {
		t.Fatal("expected non-empty session token")
	}
	if !st.ValidateSessionToken(token) {
		t.Fatal("expected issued session token to be valid")
	}

	reloaded, err := store.Open(dir)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	if !reloaded.ValidateSessionToken(token) {
		t.Fatal("expected session token to stay valid after reload")
	}
	if reloaded.ValidateSessionToken("wrong-token") {
		t.Fatal("expected wrong token to be rejected")
	}

	raw, err := os.ReadFile(filepath.Join(dir, "controller-state.json"))
	if err != nil {
		t.Fatalf("read persisted state file: %v", err)
	}
	if strings.Contains(string(raw), "one-time-secret-123") || strings.Contains(string(raw), token) {
		t.Fatal("persisted state file must store hashes, not plaintext secret or token")
	}
}

func TestStorePairingSecretIsSingleUseAndReplacesPriorSession(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	if err := st.SetPairingSecret("first-secret"); err != nil {
		t.Fatalf("set first secret: %v", err)
	}

	if _, err := st.ExchangePairingSecret("wrong-secret"); !errors.Is(err, store.ErrInvalidPairingSecret) {
		t.Fatalf("expected ErrInvalidPairingSecret for wrong secret, got %v", err)
	}

	firstToken, err := st.ExchangePairingSecret("first-secret")
	if err != nil {
		t.Fatalf("exchange first secret: %v", err)
	}

	if _, err := st.ExchangePairingSecret("first-secret"); !errors.Is(err, store.ErrInvalidPairingSecret) {
		t.Fatalf("expected ErrInvalidPairingSecret on reuse, got %v", err)
	}

	if err := st.SetPairingSecret("second-secret"); err != nil {
		t.Fatalf("set second secret: %v", err)
	}
	secondToken, err := st.ExchangePairingSecret("second-secret")
	if err != nil {
		t.Fatalf("exchange second secret: %v", err)
	}
	if secondToken == firstToken {
		t.Fatal("expected fresh session token on re-pairing")
	}
	if st.ValidateSessionToken(firstToken) {
		t.Fatal("expected prior session token to be revoked")
	}
	if !st.ValidateSessionToken(secondToken) {
		t.Fatal("expected new session token to be valid")
	}

	reloaded, err := store.Open(dir)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	if reloaded.ValidateSessionToken(firstToken) {
		t.Fatal("expected prior session token to stay revoked after reload")
	}
	if !reloaded.ValidateSessionToken(secondToken) {
		t.Fatal("expected new session token to stay valid after reload")
	}
	if _, err := reloaded.ExchangePairingSecret("second-secret"); !errors.Is(err, store.ErrInvalidPairingSecret) {
		t.Fatalf("expected consumed secret to stay invalid after reload, got %v", err)
	}
}

func TestStorePersistsHostMetadataAndSeedsPairingSecretIdempotently(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	if err := st.SeedHostMetadata("mach-1", "vol-1"); err != nil {
		t.Fatalf("seed host metadata: %v", err)
	}
	if err := st.SeedPairingSecret("initial-secret"); err != nil {
		t.Fatalf("seed pairing secret: %v", err)
	}

	token, err := st.ExchangePairingSecret("initial-secret")
	if err != nil {
		t.Fatalf("exchange initial secret: %v", err)
	}

	reloaded, err := store.Open(dir)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	if err := reloaded.SeedHostMetadata("mach-override", "vol-override"); err != nil {
		t.Fatalf("seed host metadata on reload: %v", err)
	}
	if err := reloaded.SeedPairingSecret("initial-secret"); err != nil {
		t.Fatalf("reseed same pairing secret on reload: %v", err)
	}

	hostID, volumeID := reloaded.HostMetadata()
	if hostID != "mach-1" || volumeID != "vol-1" {
		t.Fatalf("expected preserved metadata (mach-1, vol-1), got (%q, %q)", hostID, volumeID)
	}
	if _, err := reloaded.ExchangePairingSecret("initial-secret"); !errors.Is(err, store.ErrInvalidPairingSecret) {
		t.Fatalf("expected consumed seeded secret not to re-activate on reload, got %v", err)
	}
	if !reloaded.ValidateSessionToken(token) {
		t.Fatal("expected existing session token to remain valid")
	}

	if err := reloaded.SeedPairingSecret("rotated-secret"); err != nil {
		t.Fatalf("seed rotated secret: %v", err)
	}
	newToken, err := reloaded.ExchangePairingSecret("rotated-secret")
	if err != nil {
		t.Fatalf("exchange rotated secret: %v", err)
	}
	if reloaded.ValidateSessionToken(token) {
		t.Fatal("expected previous token to be revoked after rotated pairing")
	}
	if !reloaded.ValidateSessionToken(newToken) {
		t.Fatal("expected rotated token to be valid")
	}
}

func TestStorePersistsAndClearsHostReplacementStateAcrossReload(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.SeedHostMetadata("mach-old", "vol-old"); err != nil {
		t.Fatalf("seed host metadata: %v", err)
	}

	if _, _, ok := st.PendingReplacement(); ok {
		t.Fatal("expected no pending replacement initially")
	}

	if err := st.RecordHostReplacement(
		hostprovider.HostRef{HostID: "mach-new", VolumeID: "vol-new"},
		hostprovider.HostRef{HostID: "mach-old", VolumeID: "vol-old"},
	); err != nil {
		t.Fatalf("record host replacement: %v", err)
	}

	reloaded, err := store.Open(dir)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	if err := reloaded.SeedHostMetadata("mach-old", "vol-old"); err != nil {
		t.Fatalf("reseed original metadata after reload: %v", err)
	}

	hostID, volumeID := reloaded.HostMetadata()
	if hostID != "mach-new" || volumeID != "vol-new" {
		t.Fatalf("expected updated metadata (mach-new, vol-new), got (%q, %q)", hostID, volumeID)
	}
	oldHostID, oldVolumeID, ok := reloaded.PendingReplacement()
	if !ok || oldHostID != "mach-old" || oldVolumeID != "vol-old" {
		t.Fatalf("expected pending replacement (mach-old, vol-old, true), got (%q, %q, %v)", oldHostID, oldVolumeID, ok)
	}

	if err := reloaded.ClearPendingReplacement(); err != nil {
		t.Fatalf("clear pending replacement: %v", err)
	}

	reloadedAgain, err := store.Open(dir)
	if err != nil {
		t.Fatalf("reopen store after clear: %v", err)
	}
	if _, _, ok := reloadedAgain.PendingReplacement(); ok {
		t.Fatal("expected pending replacement to be cleared across reload")
	}
	hostID, volumeID = reloadedAgain.HostMetadata()
	if hostID != "mach-new" || volumeID != "vol-new" {
		t.Fatalf("expected active metadata preserved after clear, got (%q, %q)", hostID, volumeID)
	}
}
