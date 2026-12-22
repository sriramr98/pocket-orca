// Package manifest parses and validates a versioned Host Manifest and renders
// the pure, provider-neutral plans the Host CLI applies: image build steps
// for the Toolchain and Host State operations for the Configuration.
package manifest

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// SupportedVersion is the only Host Manifest schema version this build accepts.
const SupportedVersion = "1"

// Manifest is a parsed and validated Host Manifest.
type Manifest struct {
	Version       string         `yaml:"version"`
	Toolchain     *Toolchain     `yaml:"toolchain"`
	Configuration *Configuration `yaml:"configuration"`
	Credentials   []Credential   `yaml:"credentials"`
}

// Toolchain is the languages, SDKs, and agent-harness CLIs baked into the
// Orca Host image. Languages install via mise with pinned versions, SDKs
// install via dedicated installers with pinned versions, harnesses install via
// package managers, and run passes arbitrary shell through to the image build.
type Toolchain struct {
	Languages map[string]string `yaml:"languages"`
	SDKs      *SDKs             `yaml:"sdks"`
	Harnesses map[string]string `yaml:"harnesses"`
	Run       []string          `yaml:"run"`
}

// SDKs are the dedicated-installer SDKs baked into the Orca Host image. Flutter
// pins a single release version; the Android SDK pins platforms and build-tools
// installed via sdkmanager.
type SDKs struct {
	Flutter *string     `yaml:"flutter"`
	Android *AndroidSDK `yaml:"android"`
}

// AndroidSDK is the Android SDK with its pinned platforms and build-tools.
type AndroidSDK struct {
	Platforms  []string `yaml:"platforms"`
	BuildTools []string `yaml:"build-tools"`
}

// Configuration is the non-secret per-user settings (Git identity and dotfiles)
// applied to Host State.
type Configuration struct {
	Git              *GitIdentity `yaml:"git"`
	Dotfiles         string       `yaml:"dotfiles"`
	AutoSleepMinutes *int         `yaml:"auto-sleep-minutes"`
}

// GitIdentity is the owner's commit name and email.
type GitIdentity struct {
	Name  string `yaml:"name"`
	Email string `yaml:"email"`
}

// Credential is a secret the Orca Host uses on the owner's behalf. When Path is
// set, deploy reads the secret value from that local file and syncs it.
type Credential struct {
	Name string `yaml:"name"`
	Type string `yaml:"type"`
	Path string `yaml:"path,omitempty"`
}

// Parse parses and validates a Host Manifest document, rejecting unknown keys,
// missing required fields, malformed values, and a missing or unsupported
// version.
func Parse(data []byte) (Manifest, error) {
	var m Manifest
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil {
		if errors.Is(err, io.EOF) {
			return Manifest{}, errors.New("host manifest is empty")
		}
		return Manifest{}, fmt.Errorf("parse host manifest: %w", err)
	}
	if err := validate(&m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

func validate(m *Manifest) error {
	if m.Version == "" {
		return errors.New(`host manifest is missing required field "version"`)
	}
	if m.Version != SupportedVersion {
		return fmt.Errorf("unsupported host manifest version %q: supported version is %q", m.Version, SupportedVersion)
	}
	if err := validateToolchain(m.Toolchain); err != nil {
		return err
	}
	if err := validateCredentials(m.Credentials); err != nil {
		return err
	}
	if m.Configuration == nil {
		return nil
	}
	if m.Configuration.Git == nil {
		return errors.New(`host manifest "configuration" section is missing required field "git"`)
	}

	git := m.Configuration.Git
	git.Name = strings.TrimSpace(git.Name)
	git.Email = strings.TrimSpace(git.Email)
	if git.Name == "" {
		return errors.New(`host manifest "configuration.git.name" is required`)
	}
	if git.Email == "" {
		return errors.New(`host manifest "configuration.git.email" is required`)
	}
	if !isValidEmail(git.Email) {
		return fmt.Errorf(`host manifest "configuration.git.email" value %q is malformed`, git.Email)
	}

	m.Configuration.Dotfiles = strings.TrimSpace(m.Configuration.Dotfiles)
	if m.Configuration.Dotfiles != "" && !isValidDotfilesURL(m.Configuration.Dotfiles) {
		return fmt.Errorf(`host manifest "configuration.dotfiles" value %q must be an http(s) URL`, m.Configuration.Dotfiles)
	}
	if m.Configuration.AutoSleepMinutes != nil && *m.Configuration.AutoSleepMinutes < 0 {
		return fmt.Errorf(`host manifest "configuration.auto-sleep-minutes" must be 0 or greater, got %d`, *m.Configuration.AutoSleepMinutes)
	}
	return nil
}

func validateToolchain(t *Toolchain) error {
	if t == nil {
		return nil
	}
	if err := validateLanguages(t); err != nil {
		return err
	}
	if err := validateSDKs(t.SDKs); err != nil {
		return err
	}
	if err := validateHarnesses(t); err != nil {
		return err
	}
	if err := validateRun(t.Run); err != nil {
		return err
	}
	return nil
}

// normalizeRequiredStringMap trims each key and value, rejects empty names and
// empty values, and returns the normalized map. section and noun name the
// manifest location and entry kind in error messages; valueLabel names what the
// value must provide (e.g. "pinned version" or "version").
func normalizeRequiredStringMap(m map[string]string, section, noun, valueLabel string) (map[string]string, error) {
	normalized := make(map[string]string, len(m))
	for key, value := range m {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" {
			return nil, fmt.Errorf(`host manifest %q contains a %s with an empty name`, section, noun)
		}
		if value == "" {
			return nil, fmt.Errorf(`host manifest %q entry %q has no %s`, section, key, valueLabel)
		}
		normalized[key] = value
	}
	return normalized, nil
}

// normalizeStringList trims each element and rejects empty elements, returning
// the normalized slice. section names the manifest location in error messages.
func normalizeStringList(items []string, section string) ([]string, error) {
	normalized := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			return nil, fmt.Errorf(`host manifest %q contains an empty entry`, section)
		}
		normalized = append(normalized, item)
	}
	return normalized, nil
}

func validateLanguages(t *Toolchain) error {
	normalized, err := normalizeRequiredStringMap(t.Languages, "toolchain.languages", "language", "pinned version")
	if err != nil {
		return err
	}
	t.Languages = normalized
	return nil
}

func validateSDKs(s *SDKs) error {
	if s == nil {
		return nil
	}
	if s.Flutter != nil {
		version := strings.TrimSpace(*s.Flutter)
		if version == "" {
			return errors.New(`host manifest "toolchain.sdks.flutter" has no pinned version`)
		}
		s.Flutter = &version
	}
	if err := validateAndroidSDK(s.Android); err != nil {
		return err
	}
	return nil
}

func validateAndroidSDK(a *AndroidSDK) error {
	if a == nil {
		return nil
	}
	platforms, err := normalizeStringList(a.Platforms, "toolchain.sdks.android.platforms")
	if err != nil {
		return err
	}
	buildTools, err := normalizeStringList(a.BuildTools, "toolchain.sdks.android.build-tools")
	if err != nil {
		return err
	}
	if len(platforms) == 0 && len(buildTools) == 0 {
		return errors.New(`host manifest "toolchain.sdks.android" must declare at least one platform or build-tool`)
	}
	a.Platforms = platforms
	a.BuildTools = buildTools
	return nil
}

func validateHarnesses(t *Toolchain) error {
	normalized, err := normalizeRequiredStringMap(t.Harnesses, "toolchain.harnesses", "harness", "version")
	if err != nil {
		return err
	}
	for name := range normalized {
		if _, ok := harnessPackages[name]; !ok {
			return fmt.Errorf(`host manifest "toolchain.harnesses" contains unknown harness %q`, name)
		}
	}
	t.Harnesses = normalized
	return nil
}

func validateRun(run []string) error {
	for i, step := range run {
		step = strings.TrimSpace(step)
		if step == "" {
			return fmt.Errorf(`host manifest "toolchain.run" step %d is empty`, i)
		}
		run[i] = step
	}
	return nil
}

// validCredentialTypes is the set of credential types the Host Manifest schema
// accepts in its deferred Credentials section.
var validCredentialTypes = map[string]bool{
	"pat":     true,
	"api-key": true,
	"login":   true,
}

var validEnvVarNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// validateCredentials accepts and validates the declared Credentials section.
func validateCredentials(creds []Credential) error {
	for i := range creds {
		c := &creds[i]
		c.Name = strings.TrimSpace(c.Name)
		c.Type = strings.TrimSpace(c.Type)
		c.Path = strings.TrimSpace(c.Path)
		if c.Name == "" {
			return fmt.Errorf(`host manifest "credentials" entry %d is missing required field "name"`, i)
		}
		if c.Type == "" {
			return fmt.Errorf(`host manifest "credentials" entry %d is missing required field "type"`, i)
		}
		if !validCredentialTypes[c.Type] {
			return fmt.Errorf(`host manifest "credentials" entry %q has unknown type %q`, c.Name, c.Type)
		}
		if (c.Path != "" || c.Type == "pat" || c.Type == "api-key") && !validEnvVarNamePattern.MatchString(c.Name) {
			return fmt.Errorf(`host manifest "credentials" entry %q must use a valid environment variable name`, c.Name)
		}
	}
	return nil
}

func isValidEmail(email string) bool {
	if email == "" || email != strings.TrimSpace(email) {
		return false
	}
	if strings.ContainsAny(email, " \t\r\n") {
		return false
	}
	at := strings.IndexByte(email, '@')
	if at <= 0 || at == len(email)-1 {
		return false
	}
	return strings.IndexByte(email[at+1:], '@') == -1
}

func isValidDotfilesURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return u.Host != ""
}
