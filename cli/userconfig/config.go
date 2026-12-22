// Package userconfig persists Hosted Orca Installation settings under ~/.config/hosted-orca/config.json.
package userconfig

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Installation holds the saved provider and manifest settings for one Hosted Orca Installation.
type Installation struct {
	Name                string `json:"name"`
	Provider            string `json:"provider,omitempty"`
	ControllerApp       string `json:"controller_app"`
	ControllerURL       string `json:"controller_url,omitempty"`
	HostApp             string `json:"host_app"`
	OrgSlug             string `json:"org,omitempty"`
	Region              string `json:"region"`
	HostVolumeSizeGB    int    `json:"host_volume_gb"`
	ManifestPath        string `json:"manifest_path,omitempty"`
	HostID              string `json:"host_id,omitempty"`
	HostVolumeID        string `json:"host_volume_id,omitempty"`
	AWSAccountID        string `json:"aws_account_id,omitempty"`
	AWSProfile          string `json:"aws_profile,omitempty"`
	AWSLambdaFunction   string `json:"aws_lambda_function,omitempty"`
	AWSDynamoTable      string `json:"aws_dynamodb_table,omitempty"`
	AWSLaunchTemplateID string `json:"aws_launch_template_id,omitempty"`
	AWSSecurityGroupID  string `json:"aws_security_group_id,omitempty"`
	AWSInstanceType     string `json:"aws_instance_type,omitempty"`
	AWSControllerRole   string `json:"aws_controller_role,omitempty"`
	AWSHostRole         string `json:"aws_host_role,omitempty"`
	AWSHostProfile      string `json:"aws_host_profile,omitempty"`
}

// EffectiveProvider returns the normalized Host Provider name ("fly" by default).
func (i Installation) EffectiveProvider() string {
	trimmed := strings.ToLower(strings.TrimSpace(i.Provider))
	if trimmed == "" {
		return "fly"
	}
	return trimmed
}

// Config stores all known Installations and the active default Installation name.
type Config struct {
	Current       string                  `json:"current,omitempty"`
	Installations map[string]Installation `json:"installations,omitempty"`
}

// DefaultPath returns ~/.config/hosted-orca/config.json.
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", "hosted-orca", "config.json"), nil
}

// Load reads Config from path. A missing file returns an empty Config.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{Installations: map[string]Installation{}}, nil
		}
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	if cfg.Installations == nil {
		cfg.Installations = map[string]Installation{}
	}
	return cfg, nil
}

// Save writes Config to path with 0600 permissions.
func Save(path string, cfg Config) error {
	if cfg.Installations == nil {
		cfg.Installations = map[string]Installation{}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write config %s: %w", path, err)
	}
	return nil
}

// Put saves inst and makes it the current Installation.
func (c *Config) Put(inst Installation) {
	if c.Installations == nil {
		c.Installations = map[string]Installation{}
	}
	c.Installations[inst.Name] = inst
	c.Current = inst.Name
}

// Resolve returns the named Installation or the current default when name is empty.
func (c *Config) Resolve(name string) (Installation, error) {
	target := strings.TrimSpace(name)
	if target == "" {
		target = strings.TrimSpace(c.Current)
	}
	if target == "" {
		return Installation{}, errors.New("no active Installation; run `orca-host deploy` first or pass `--name`")
	}
	inst, ok := c.Installations[target]
	if !ok {
		return Installation{}, fmt.Errorf("Installation %q not found in config; run `orca-host list` to see available Installations", target)
	}
	return inst, nil
}

// ResolveForManifest resolves by explicit name first, then by matching
// manifestPath against saved Installations, and finally by Current.
func (c *Config) ResolveForManifest(name, manifestPath string) (Installation, error) {
	if strings.TrimSpace(name) != "" {
		return c.Resolve(name)
	}
	if strings.TrimSpace(manifestPath) != "" {
		if inst, ok := c.FindByManifestPath(manifestPath); ok {
			return inst, nil
		}
	}
	return c.Resolve("")
}

// FindByManifestPath returns the saved Installation whose manifest_path matches
// manifestPath after canonicalization. Checks Current first when multiple match.
func (c *Config) FindByManifestPath(manifestPath string) (Installation, bool) {
	target := canonicalManifestPath(manifestPath)
	if target == "" {
		return Installation{}, false
	}
	if c.Current != "" {
		if inst, ok := c.Installations[c.Current]; ok && canonicalManifestPath(inst.ManifestPath) == target {
			return inst, true
		}
	}
	for _, name := range c.SortedNames() {
		inst := c.Installations[name]
		if canonicalManifestPath(inst.ManifestPath) == target {
			return inst, true
		}
	}
	return Installation{}, false
}

func canonicalManifestPath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return filepath.Clean(trimmed)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	dirResolved, dirErr := filepath.EvalSymlinks(filepath.Dir(abs))
	if dirErr == nil {
		return filepath.Join(dirResolved, filepath.Base(abs))
	}
	return filepath.Clean(abs)
}

// Use switches the current Installation to name.
func (c *Config) Use(name string) error {
	target := strings.TrimSpace(name)
	if target == "" {
		return errors.New("Installation name is required")
	}
	if _, ok := c.Installations[target]; !ok {
		return fmt.Errorf("Installation %q not found", target)
	}
	c.Current = target
	return nil
}

// Remove deletes name from Installations and updates Current if needed.
func (c *Config) Remove(name string) {
	delete(c.Installations, name)
	if c.Current != name {
		return
	}
	names := c.SortedNames()
	if len(names) > 0 {
		c.Current = names[0]
		return
	}
	c.Current = ""
}

// SortedNames returns all saved Installation names in sorted order.
func (c *Config) SortedNames() []string {
	names := make([]string, 0, len(c.Installations))
	for name := range c.Installations {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// GenerateName creates a default Installation name of the form orca-<6-hex>.
func GenerateName() (string, error) {
	buf := make([]byte, 3)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate Installation name: %w", err)
	}
	return "orca-" + hex.EncodeToString(buf), nil
}

// DeriveAppNames derives the Lifecycle Controller and Orca Host Fly App names from an Installation name.
func DeriveAppNames(name string) (controllerApp string, hostApp string) {
	trimmed := strings.TrimSpace(name)
	return trimmed + "-controller", trimmed + "-host"
}
