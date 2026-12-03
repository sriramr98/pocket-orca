// Package manifest parses and validates a versioned Host Manifest and renders
// the pure, provider-neutral plans the setup tool applies: image build steps
// for the Toolchain and Host State operations for the Configuration.
package manifest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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
	Git      *GitIdentity `yaml:"git"`
	Dotfiles string       `yaml:"dotfiles"`
}

// GitIdentity is the owner's commit name and email.
type GitIdentity struct {
	Name  string `yaml:"name"`
	Email string `yaml:"email"`
}

// Credential is a declared-but-not-yet-injected secret the Orca Host will use
// on the owner's behalf. This increment only records the declaration; injection
// into Host State is deferred to a future secrets increment.
type Credential struct {
	Name string `yaml:"name"`
	Type string `yaml:"type"`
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

// validateCredentials accepts and validates the declared Credentials section.
// It records the declaration only: nothing is injected, matching the deferred
// secrets design.
func validateCredentials(creds []Credential) error {
	for i := range creds {
		c := &creds[i]
		c.Name = strings.TrimSpace(c.Name)
		c.Type = strings.TrimSpace(c.Type)
		if c.Name == "" {
			return fmt.Errorf(`host manifest "credentials" entry %d is missing required field "name"`, i)
		}
		if c.Type == "" {
			return fmt.Errorf(`host manifest "credentials" entry %d is missing required field "type"`, i)
		}
		if !validCredentialTypes[c.Type] {
			return fmt.Errorf(`host manifest "credentials" entry %q has unknown type %q`, c.Name, c.Type)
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
		lines = append(lines, `[ -d "$HOME/.dotfiles" ] || git clone `+shellQuote(p.Dotfiles)+` "$HOME/.dotfiles"`)
	}
	return strings.Join(lines, "\n")
}

// ToolchainPlan returns the pure image build steps that realize this
// Manifest's Toolchain. Languages install via mise with pinned versions locked
// to a lockfile; SDKs install via dedicated installers (Flutter verifies its
// download checksum); harnesses install via package managers; and run steps
// pass through verbatim. It is empty when no toolchain sub-kinds are declared.
func (m Manifest) ToolchainPlan() ToolchainPlan {
	if m.Toolchain == nil {
		return ToolchainPlan{}
	}

	var steps []string

	if len(m.Toolchain.Languages) > 0 {
		langs := make([]string, 0, len(m.Toolchain.Languages))
		for lang := range m.Toolchain.Languages {
			langs = append(langs, lang)
		}
		sort.Strings(langs)
		for _, lang := range langs {
			steps = append(steps, "mise install "+lang+"@"+m.Toolchain.Languages[lang])
		}
		// Pin the resolved versions into a lockfile, then re-install from the
		// lockfile so a rebuild reproduces the same versions rather than
		// silently drifting. (mise pins versions; it does not verify checksums.)
		steps = append(steps, "mise lock", "mise install --locked")
	}

	if s := m.Toolchain.SDKs; s != nil {
		if s.Flutter != nil && *s.Flutter != "" {
			steps = append(steps, renderFlutterInstall(*s.Flutter))
		}
		if s.Android != nil {
			if step := renderAndroidSDKInstall(s.Android); step != "" {
				steps = append(steps, step)
			}
		}
	}

	if len(m.Toolchain.Harnesses) > 0 {
		names := make([]string, 0, len(m.Toolchain.Harnesses))
		for name := range m.Toolchain.Harnesses {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			steps = append(steps, renderHarnessInstall(name, m.Toolchain.Harnesses[name]))
		}
	}

	steps = append(steps, m.Toolchain.Run...)

	return ToolchainPlan{Steps: steps}
}

// harnessPackages is the single source of truth for harness names: it maps each
// accepted harness name to its npm install target, and its keys are exactly the
// names the manifest schema accepts.
var harnessPackages = map[string]string{
	"claude-code": "@anthropic-ai/claude-code",
	"opencode":    "opencode-ai",
}

// renderFlutterInstall returns the dedicated-installer step that downloads and
// verifies the pinned Flutter release, extracts it, and links the flutter
// binary. Flutter's GCS release bucket publishes a .sha256sum next to each
// archive, so the download is verified before extraction.
func renderFlutterInstall(version string) string {
	archive := "flutter_linux_" + version + "-stable.tar.xz"
	url := "https://storage.googleapis.com/flutter_infra_release/releases/stable/linux/" + archive
	return "curl -fsSL " + shellQuote(url) + " -o /tmp/" + archive +
		" && curl -fsSL " + shellQuote(url+".sha256sum") + " -o /tmp/" + archive + ".sha256sum" +
		" && (cd /tmp && sha256sum -c " + archive + ".sha256sum)" +
		" && tar -xJf /tmp/" + archive + " -C /opt" +
		" && rm -f /tmp/" + archive + " /tmp/" + archive + ".sha256sum" +
		" && ln -sf /opt/flutter/bin/flutter /usr/local/bin/flutter"
}

// Android command-line tools install target and SDK root.
const (
	androidCommandLineToolsURL = "https://dl.google.com/android/repository/commandlinetools-linux-11076708_latest.zip"
	androidSDKRoot             = "/opt/android-sdk"
)

// renderAndroidSDKInstall returns the dedicated-installer step that installs the
// Android command-line tools (which provide sdkmanager), accepts the SDK
// licenses, and then installs the pinned platforms and build-tools.
func renderAndroidSDKInstall(a *AndroidSDK) string {
	if a == nil || (len(a.Platforms) == 0 && len(a.BuildTools) == 0) {
		return ""
	}
	pkgs := make([]string, 0, len(a.Platforms)+len(a.BuildTools))
	for _, p := range a.Platforms {
		pkgs = append(pkgs, "platforms;android-"+p)
	}
	for _, b := range a.BuildTools {
		pkgs = append(pkgs, "build-tools;"+b)
	}
	quoted := make([]string, len(pkgs))
	for i, p := range pkgs {
		quoted[i] = shellQuote(p)
	}
	sdkmanager := androidSDKRoot + "/cmdline-tools/latest/bin/sdkmanager"
	return "apt-get update && apt-get install -y --no-install-recommends unzip default-jre-headless" +
		" && mkdir -p " + androidSDKRoot + "/cmdline-tools" +
		" && curl -fsSL " + shellQuote(androidCommandLineToolsURL) + " -o /tmp/cmdline-tools.zip" +
		" && unzip -q /tmp/cmdline-tools.zip -d " + androidSDKRoot + "/cmdline-tools" +
		" && mv " + androidSDKRoot + "/cmdline-tools/cmdline-tools " + androidSDKRoot + "/cmdline-tools/latest" +
		" && rm -f /tmp/cmdline-tools.zip" +
		" && yes | " + sdkmanager + " --sdk_root=" + androidSDKRoot + " --licenses" +
		" && " + sdkmanager + " --sdk_root=" + androidSDKRoot + " --install " + strings.Join(quoted, " ")
}

// renderHarnessInstall returns the package-manager install step for a declared
// harness at the given version (or "latest").
func renderHarnessInstall(name, version string) string {
	return "npm install -g --no-audit --no-fund " + harnessPackages[name] + "@" + version
}

// RenderScript renders the plan as a POSIX shell script the setup tool bakes
// into the Orca Host image. It is empty when the plan has no steps.
func (p ToolchainPlan) RenderScript() string {
	return strings.Join(p.Steps, "\n")
}

// ToolchainFingerprint returns a stable hash identifying the image build that
// realizes this Manifest's Toolchain. It is the SHA-256 of the rendered build
// steps, so a Configuration-only change leaves it unchanged. It returns ""
// when the Toolchain is empty, so callers can treat an empty fingerprint as
// "no toolchain to bake".
func (m Manifest) ToolchainFingerprint() string {
	script := m.ToolchainPlan().RenderScript()
	if script == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(script))
	return hex.EncodeToString(sum[:])
}

// RenderDockerfile returns base with the Toolchain baked in as an additional
// image layer: mise is installed first, then each rendered step becomes a RUN
// instruction. It returns base unchanged when the plan has no steps.
func (p ToolchainPlan) RenderDockerfile(base string) string {
	if len(p.Steps) == 0 {
		return base
	}
	var b strings.Builder
	b.WriteString(strings.TrimRight(base, "\n"))
	b.WriteString("\n\n")
	b.WriteString("# Install mise, the version manager that pins each declared language.\n")
	b.WriteString("RUN curl -fsSL https://mise.run | MISE_INSTALL_PATH=/usr/local/bin/mise sh\n")
	b.WriteString("ENV MISE_DATA_DIR=/opt/mise\n")
	b.WriteString("\n")
	b.WriteString("# Bake the declared Toolchain into the image.\n")
	for _, step := range p.Steps {
		b.WriteString("RUN " + step + "\n")
	}
	return b.String()
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
