package userconfig

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SecretDisplayPath returns the standard Host Manifest secret file path under ~/.config/hosted-orca/secrets/.
func SecretDisplayPath(filename string) string {
	return "~/.config/hosted-orca/secrets/" + strings.TrimSpace(filename)
}

// ExpandPath resolves a leading ~ against homeDir (or os.UserHomeDir when empty).
func ExpandPath(rawPath, homeDir string) (string, error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return "", errors.New("secret path is empty")
	}
	if trimmed != "~" && !strings.HasPrefix(trimmed, "~/") {
		return trimmed, nil
	}
	home := strings.TrimSpace(homeDir)
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
	}
	if trimmed == "~" {
		return home, nil
	}
	return filepath.Join(home, trimmed[2:]), nil
}

// WriteSecretFile writes value to rawPath with 0600 permissions inside a 0700 parent folder.
func WriteSecretFile(rawPath, value, homeDir string) error {
	trimmedVal := strings.TrimSpace(value)
	if trimmedVal == "" {
		return errors.New("secret value is empty")
	}
	resolved, err := ExpandPath(rawPath, homeDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(resolved), 0o700); err != nil {
		return fmt.Errorf("create secret directory: %w", err)
	}
	if err := os.WriteFile(resolved, []byte(trimmedVal+"\n"), 0o600); err != nil {
		return fmt.Errorf("write secret file %s: %w", rawPath, err)
	}
	return nil
}

// ReadSecretFile reads and trims a secret file from rawPath, failing when missing or empty.
func ReadSecretFile(rawPath, homeDir string) (string, error) {
	resolved, err := ExpandPath(rawPath, homeDir)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return "", fmt.Errorf("read secret file %s: %w", rawPath, err)
	}
	val := strings.TrimSpace(string(data))
	if val == "" {
		return "", fmt.Errorf("secret file %s is empty", rawPath)
	}
	return val, nil
}
