// Package manifest parses and validates a versioned Host Manifest and renders
// the pure, provider-neutral plans the setup tool applies: image build steps
// for the Toolchain and Host State operations for the Configuration.
package manifest

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/url"
	"sort"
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
}

// Toolchain is the languages, SDKs, and agent-harness CLIs baked into the
// Orca Host image. For this increment only languages are declared; each
// language pins an exact version installed via mise.
type Toolchain struct {
	Languages map[string]string `yaml:"languages"`
}

// Configuration is the non-secret per-user settings (Git identity and dotfiles)
// applied to Host State.
type Configuration struct {
	Git      *GitIdentity `yaml:"git"`
	Dotfiles string       `yaml:"dotfiles"`
}

// GitIdentity is the owner's commit name and email.
type GitIdentity struct {
	Name  string `yaml:"name"`
	Email string `yaml:"email"`
}

// ConfigurationPlan is the pure, provider-neutral set of operations the setup
// tool applies to Host State to realize a Configuration. It is deterministic
// and carries no secrets or provider-specific fields.
type ConfigurationPlan struct {
	GitIdentity GitIdentity
	Dotfiles    string
}

// ToolchainPlan is the pure, provider-neutral set of image build steps the
// setup tool bakes into the Orca Host image to realize a Toolchain. It is
// deterministic and carries no provider-specific fields.
type ToolchainPlan struct {
	Steps []string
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
	return nil
}

func validateToolchain(t *Toolchain) error {
	if t == nil {
		return nil
	}
	normalized := make(map[string]string, len(t.Languages))
	for lang, version := range t.Languages {
		lang = strings.TrimSpace(lang)
		version = strings.TrimSpace(version)
		if lang == "" {
			return errors.New(`host manifest "toolchain.languages" contains a language with an empty name`)
		}
		if version == "" {
			return fmt.Errorf(`host manifest "toolchain.languages.%s" has no pinned version`, lang)
		}
		normalized[lang] = version
	}
	t.Languages = normalized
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

// ConfigurationPlan returns the pure operations that realize this Manifest's
// Configuration in Host State.
func (m Manifest) ConfigurationPlan() ConfigurationPlan {
	if m.Configuration == nil {
		return ConfigurationPlan{}
	}
	var plan ConfigurationPlan
	if m.Configuration.Git != nil {
		plan.GitIdentity = *m.Configuration.Git
	}
	plan.Dotfiles = m.Configuration.Dotfiles
	return plan
}

// RenderScript renders the plan as a POSIX shell script the setup tool runs on
// the Orca Host over the existing SSH control path. It is empty when the plan
// has nothing to apply.
func (p ConfigurationPlan) RenderScript() string {
	var lines []string
	if p.GitIdentity.Name != "" {
		lines = append(lines, "git config --global user.name "+shellQuote(p.GitIdentity.Name))
	}
	if p.GitIdentity.Email != "" {
		lines = append(lines, "git config --global user.email "+shellQuote(p.GitIdentity.Email))
	}
	if p.Dotfiles != "" {
		lines = append(lines, "git clone "+shellQuote(p.Dotfiles)+` "$HOME/.dotfiles"`)
	}
	return strings.Join(lines, "\n")
}

// ToolchainPlan returns the pure image build steps that realize this
// Manifest's Toolchain. Languages install via mise with pinned versions and
// download verification. It is empty when no languages are declared.
func (m Manifest) ToolchainPlan() ToolchainPlan {
	if m.Toolchain == nil || len(m.Toolchain.Languages) == 0 {
		return ToolchainPlan{}
	}

	langs := make([]string, 0, len(m.Toolchain.Languages))
	for lang := range m.Toolchain.Languages {
		langs = append(langs, lang)
	}
	sort.Strings(langs)

	steps := make([]string, 0, len(langs)+2)
	for _, lang := range langs {
		steps = append(steps, "mise install "+lang+"@"+m.Toolchain.Languages[lang])
	}
	// Record exact versions and checksums, then re-install from the lockfile so
	// downloads are verified rather than silently drifting.
	steps = append(steps, "mise lock", "mise install --locked")
	return ToolchainPlan{Steps: steps}
}

// RenderScript renders the plan as a POSIX shell script the setup tool bakes
// into the Orca Host image. It is empty when the plan has no steps.
func (p ToolchainPlan) RenderScript() string {
	return strings.Join(p.Steps, "\n")
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
