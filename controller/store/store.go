// Package store persists Lifecycle Controller pairing state and Orca Host metadata.
package store

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/hosted-orca/controller/hostprovider"
)

const stateFileName = "controller-state.json"

// ErrInvalidPairingSecret reports a missing, incorrect, or already-used pairing secret.
var ErrInvalidPairingSecret = errors.New("invalid pairing secret")

// StateStore persists Controller Pairing hashes and Orca Host identifiers.
type StateStore interface {
	SeedHostMetadata(hostID, volumeID string) error
	SeedPairingSecret(secret string) error
	SeedPairingSecretHash(secretHash string) error
	HostMetadata() (hostID string, volumeID string)
	RecordHostReplacement(next, prev hostprovider.HostRef) error
	PendingReplacement() (hostID string, volumeID string, hasPending bool)
	ClearPendingReplacement() error
	ExchangePairingSecret(secret string) (string, error)
	ValidateSessionToken(token string) bool
}

// PendingReplacedHost holds the resource identifiers of a previous Orca Host
// waiting for explicit deletion confirmation.
type PendingReplacedHost struct {
	HostID   string `json:"host_id,omitempty"`
	VolumeID string `json:"volume_id,omitempty"`
}

// PersistedState holds serialized Controller Pairing and Orca Host state.
type PersistedState struct {
	HostID                  string               `json:"host_id,omitempty"`
	VolumeID                string               `json:"volume_id,omitempty"`
	PendingReplacedHost     *PendingReplacedHost `json:"pending_replaced_host,omitempty"`
	PairingSecretHash       string               `json:"pairing_secret_hash,omitempty"`
	SeededPairingSecretHash string               `json:"seeded_pairing_secret_hash,omitempty"`
	SessionTokenHash        string               `json:"session_token_hash,omitempty"`
}

// Store persists Controller Pairing hashes and Orca Host identifiers on disk.
type Store struct {
	mu    sync.Mutex
	path  string
	state PersistedState
}

var _ StateStore = (*Store)(nil)

// Open loads or creates persistent controller state inside dataDir.
func Open(dataDir string) (*Store, error) {
	if dataDir == "" {
		return nil, errors.New("data directory is required")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}

	path := filepath.Join(dataDir, stateFileName)
	st := &Store{path: path}

	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return st, nil
		}
		return nil, fmt.Errorf("read controller state: %w", err)
	}

	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &st.state); err != nil {
			return nil, fmt.Errorf("decode controller state: %w", err)
		}
	}
	return st, nil
}

// SetPairingSecret hashes secret and stores it as the active one-time pairing secret.
func (s *Store) SetPairingSecret(secret string) error {
	if secret == "" {
		return errors.New("pairing secret is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	s.state.PairingSecretHash = HashSecret(secret)
	return s.saveLocked()
}

// SeedPairingSecret activates secret once if its hash differs from the last seeded secret.
func (s *Store) SeedPairingSecret(secret string) error {
	if secret == "" {
		return nil
	}
	return s.SeedPairingSecretHash(HashSecret(secret))
}

// SeedPairingSecretHash activates a pre-hashed pairing secret once if it differs
// from the last seeded secret hash.
func (s *Store) SeedPairingSecretHash(secretHash string) error {
	if secretHash == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.state.SeededPairingSecretHash == secretHash {
		return nil
	}
	s.state.PairingSecretHash = secretHash
	s.state.SeededPairingSecretHash = secretHash
	return s.saveLocked()
}

// SeedHostMetadata persists Orca Host machine and volume IDs when not already set.
func (s *Store) SeedHostMetadata(hostID, volumeID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	changed := false
	if s.state.HostID == "" && hostID != "" {
		s.state.HostID = hostID
		changed = true
	}
	if s.state.VolumeID == "" && volumeID != "" {
		s.state.VolumeID = volumeID
		changed = true
	}
	if !changed {
		return nil
	}
	return s.saveLocked()
}

// HostMetadata returns the persisted Orca Host machine and volume IDs.
func (s *Store) HostMetadata() (hostID string, volumeID string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.state.HostID, s.state.VolumeID
}

// RecordHostReplacement updates the active Orca Host machine and volume IDs and
// saves the previous resource IDs until explicit deletion confirmation.
func (s *Store) RecordHostReplacement(next, prev hostprovider.HostRef) error {
	if next.HostID == "" || next.VolumeID == "" {
		return errors.New("new host ID and volume ID are required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	s.state.HostID = next.HostID
	s.state.VolumeID = next.VolumeID
	if prev.HostID != "" || prev.VolumeID != "" {
		s.state.PendingReplacedHost = &PendingReplacedHost{
			HostID:   prev.HostID,
			VolumeID: prev.VolumeID,
		}
	} else {
		s.state.PendingReplacedHost = nil
	}
	return s.saveLocked()
}

// PendingReplacement returns the previous Orca Host machine and volume IDs
// waiting for explicit deletion confirmation.
func (s *Store) PendingReplacement() (hostID string, volumeID string, hasPending bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.state.PendingReplacedHost == nil {
		return "", "", false
	}
	if s.state.PendingReplacedHost.HostID == "" && s.state.PendingReplacedHost.VolumeID == "" {
		return "", "", false
	}
	return s.state.PendingReplacedHost.HostID, s.state.PendingReplacedHost.VolumeID, true
}

// ClearPendingReplacement removes the pending replaced Orca Host IDs after deletion.
func (s *Store) ClearPendingReplacement() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.state.PendingReplacedHost == nil {
		return nil
	}
	s.state.PendingReplacedHost = nil
	return s.saveLocked()
}

// ExchangePairingSecret validates a one-time pairing secret, invalidates it,
// and saves a fresh single-device bearer session token hash.
func (s *Store) ExchangePairingSecret(secret string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if secret == "" || s.state.PairingSecretHash == "" {
		return "", ErrInvalidPairingSecret
	}
	if !ConstantTimeHashMatch(HashSecret(secret), s.state.PairingSecretHash) {
		return "", ErrInvalidPairingSecret
	}

	token, err := GenerateToken()
	if err != nil {
		return "", fmt.Errorf("generate session token: %w", err)
	}

	s.state.PairingSecretHash = ""
	s.state.SessionTokenHash = HashSecret(token)
	if err := s.saveLocked(); err != nil {
		return "", err
	}
	return token, nil
}

// ValidateSessionToken reports whether token matches the active Controller Pairing session.
func (s *Store) ValidateSessionToken(token string) bool {
	if token == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.state.SessionTokenHash == "" {
		return false
	}
	return ConstantTimeHashMatch(HashSecret(token), s.state.SessionTokenHash)
}

func (s *Store) saveLocked() error {
	payload, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode controller state: %w", err)
	}
	payload = append(payload, '\n')

	dir := filepath.Dir(s.path)
	tmp, err := os.CreateTemp(dir, "controller-state-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp state file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("set temp state permissions: %w", err)
	}
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp state file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp state file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp state file: %w", err)
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return fmt.Errorf("replace state file: %w", err)
	}
	cleanup = false
	return nil
}

// HashSecret returns the lowercase SHA-256 hex digest of value.
func HashSecret(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// ConstantTimeHashMatch reports whether two non-empty hash strings match in constant time.
func ConstantTimeHashMatch(a, b string) bool {
	if len(a) != len(b) || len(a) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// GenerateToken returns a random URL-safe bearer session token.
func GenerateToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
