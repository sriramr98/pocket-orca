package manifest_test

import (
	"strings"
	"testing"

	"github.com/hosted-orca/cli/manifest"
)

func TestParseValidConfigurationOnlyManifest(t *testing.T) {
	t.Parallel()

	got, err := manifest.Parse([]byte(`version: "1"
configuration:
  git:
    name: "Sriram R"
    email: "sriram@example.invalid"
  dotfiles: "https://github.com/owner/dotfiles"
`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}

	if got.Version != "1" {
		t.Fatalf("Version = %q, want %q", got.Version, "1")
	}
	if got.Configuration == nil {
		t.Fatalf("Configuration is nil, want non-nil")
	}
	if got.Configuration.Git == nil {
		t.Fatalf("Configuration.Git is nil, want non-nil")
	}
	if got.Configuration.Git.Name != "Sriram R" {
		t.Fatalf("Configuration.Git.Name = %q, want %q", got.Configuration.Git.Name, "Sriram R")
	}
	if got.Configuration.Git.Email != "sriram@example.invalid" {
		t.Fatalf("Configuration.Git.Email = %q, want %q", got.Configuration.Git.Email, "sriram@example.invalid")
	}
	if got.Configuration.Dotfiles != "https://github.com/owner/dotfiles" {
		t.Fatalf("Configuration.Dotfiles = %q, want %q", got.Configuration.Dotfiles, "https://github.com/owner/dotfiles")
	}
}

func TestParseAcceptsConfigurationWithoutDotfiles(t *testing.T) {
	t.Parallel()

	got, err := manifest.Parse([]byte(`version: "1"
configuration:
  git:
    name: "Sriram R"
    email: "sriram@example.invalid"
`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}
	if got.Configuration.Dotfiles != "" {
		t.Fatalf("Dotfiles = %q, want empty when undeclared", got.Configuration.Dotfiles)
	}
}

func TestParseRejectsInvalidManifests(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name:    "empty document",
			yaml:    "",
			wantErr: "empty",
		},
		{
			name: "missing version",
			yaml: `configuration:
  git:
    name: "Sriram R"
    email: "sriram@example.invalid"
`,
			wantErr: "version",
		},
		{
			name: "unsupported version",
			yaml: `version: "2"
configuration:
  git:
    name: "Sriram R"
    email: "sriram@example.invalid"
`,
			wantErr: "unsupported",
		},
		{
			name: "unknown top-level key",
			yaml: `version: "1"
toolchian:
  languages:
    go: "1.27.1"
`,
			wantErr: "toolchian",
		},
		{
			name: "unknown configuration key",
			yaml: `version: "1"
configuration:
  dotfile: "https://github.com/owner/dotfiles"
`,
			wantErr: "dotfile",
		},
		{
			name: "unknown git key",
			yaml: `version: "1"
configuration:
  git:
    name: "Sriram R"
    email: "sriram@example.invalid"
    username: "sriram"
`,
			wantErr: "username",
		},
		{
			name: "configuration missing git",
			yaml: `version: "1"
configuration:
  dotfiles: "https://github.com/owner/dotfiles"
`,
			wantErr: "git",
		},
		{
			name: "git missing name",
			yaml: `version: "1"
configuration:
  git:
    email: "sriram@example.invalid"
`,
			wantErr: "name",
		},
		{
			name: "git missing email",
			yaml: `version: "1"
configuration:
  git:
    name: "Sriram R"
`,
			wantErr: "email",
		},
		{
			name: "malformed email without at",
			yaml: `version: "1"
configuration:
  git:
    name: "Sriram R"
    email: "not-an-email"
`,
			wantErr: "email",
		},
		{
			name: "malformed email with two at signs",
			yaml: `version: "1"
configuration:
  git:
    name: "Sriram R"
    email: "a@b@c.com"
`,
			wantErr: "email",
		},
		{
			name: "malformed dotfiles URL",
			yaml: `version: "1"
configuration:
  git:
    name: "Sriram R"
    email: "sriram@example.invalid"
  dotfiles: "not a url"
`,
			wantErr: "dotfiles",
		},
		{
			name: "dotfiles with unsupported scheme",
			yaml: `version: "1"
configuration:
  git:
    name: "Sriram R"
    email: "sriram@example.invalid"
  dotfiles: "ftp://github.com/owner/dotfiles"
`,
			wantErr: "dotfiles",
		},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, err := manifest.Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("Parse(%q) expected error containing %q, got nil", tc.yaml, tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Parse(%q) error = %q, want it to contain %q", tc.yaml, err.Error(), tc.wantErr)
			}
		})
	}
}

func TestParseRejectsDuplicateKeys(t *testing.T) {
	t.Parallel()

	_, err := manifest.Parse([]byte(`version: "1"
version: "2"
`))
	if err == nil {
		t.Fatalf("Parse expected error for duplicate version key, got nil")
	}
}

func TestParseAcceptsDeclaredCredentials(t *testing.T) {
	t.Parallel()

	got, err := manifest.Parse([]byte(`version: "1"
credentials:
  - name: "GH_TOKEN"
    type: pat
    path: "~/.config/hosted-orca/secrets/gh-token"
  - name: "OPENAI_API_KEY"
    type: api-key
  - name: "ORCA_LOGIN"
    type: login
`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}

	if len(got.Credentials) != 3 {
		t.Fatalf("len(Credentials) = %d, want 3", len(got.Credentials))
	}
	if got.Credentials[0].Name != "GH_TOKEN" || got.Credentials[0].Type != "pat" || got.Credentials[0].Path != "~/.config/hosted-orca/secrets/gh-token" {
		t.Fatalf("Credentials[0] = %+v, want {GH_TOKEN pat ~/.config/hosted-orca/secrets/gh-token}", got.Credentials[0])
	}
	if got.Credentials[1].Type != "api-key" {
		t.Fatalf("Credentials[1].Type = %q, want %q", got.Credentials[1].Type, "api-key")
	}
	if got.Credentials[2].Type != "login" {
		t.Fatalf("Credentials[2].Type = %q, want %q", got.Credentials[2].Type, "login")
	}
}

func TestParseRejectsInvalidCredentials(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "credential missing name",
			yaml: `version: "1"
credentials:
  - type: pat
`,
			wantErr: "name",
		},
		{
			name: "credential missing type",
			yaml: `version: "1"
credentials:
  - name: "GH_TOKEN"
`,
			wantErr: "type",
		},
		{
			name: "credential with unknown type",
			yaml: `version: "1"
credentials:
  - name: "GH_TOKEN"
    type: ssh-key
`,
			wantErr: "ssh-key",
		},
		{
			name: "credential with path and invalid env var name",
			yaml: `version: "1"
credentials:
  - name: "gh-token"
    type: pat
    path: "~/.config/hosted-orca/secrets/gh-token"
`,
			wantErr: "environment variable",
		},
		{
			name: "pat credential without path and invalid env var name",
			yaml: `version: "1"
credentials:
  - name: "gh-token"
    type: pat
`,
			wantErr: "environment variable",
		},
		{
			name: "api-key credential without path and invalid env var name",
			yaml: `version: "1"
credentials:
  - name: "openai-key"
    type: api-key
`,
			wantErr: "environment variable",
		},
		{
			name: "credentials as non-list",
			yaml: `version: "1"
credentials:
  name: "GH_TOKEN"
  type: pat
`,
			wantErr: "unmarshal",
		},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, err := manifest.Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("Parse(%q) expected error containing %q, got nil", tc.yaml, tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Parse(%q) error = %q, want it to contain %q", tc.yaml, err.Error(), tc.wantErr)
			}
		})
	}
}

func TestConfigurationPlanCarriesGitIdentityAndDotfiles(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"
configuration:
  git:
    name: "Sriram R"
    email: "sriram@example.invalid"
  dotfiles: "https://github.com/owner/dotfiles"
`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}

	plan := m.ConfigurationPlan()
	if plan.GitIdentity.Name != "Sriram R" {
		t.Fatalf("plan.GitIdentity.Name = %q, want %q", plan.GitIdentity.Name, "Sriram R")
	}
	if plan.GitIdentity.Email != "sriram@example.invalid" {
		t.Fatalf("plan.GitIdentity.Email = %q, want %q", plan.GitIdentity.Email, "sriram@example.invalid")
	}
	if plan.Dotfiles != "https://github.com/owner/dotfiles" {
		t.Fatalf("plan.Dotfiles = %q, want %q", plan.Dotfiles, "https://github.com/owner/dotfiles")
	}
}

func TestConfigurationPlanIsEmptyWithoutConfiguration(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}

	plan := m.ConfigurationPlan()
	if plan.GitIdentity != (manifest.GitIdentity{}) {
		t.Fatalf("plan.GitIdentity = %+v, want zero value", plan.GitIdentity)
	}
	if plan.Dotfiles != "" {
		t.Fatalf("plan.Dotfiles = %q, want empty", plan.Dotfiles)
	}
}

func TestRenderScriptEmitsGitIdentityAndDotfiles(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"
configuration:
  git:
    name: "Sriram R"
    email: "sriram@example.invalid"
  dotfiles: "https://github.com/owner/dotfiles"
`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}

	got := m.ConfigurationPlan().RenderScript()
	want := "git config --global user.name 'Sriram R'\n" +
		"git config --global user.email 'sriram@example.invalid'\n" +
		`[ -d "$HOME/.dotfiles" ] || git clone 'https://github.com/owner/dotfiles' "$HOME/.dotfiles"`
	if got != want {
		t.Fatalf("RenderScript() = %q, want %q", got, want)
	}
}

func TestRenderScriptQuotesGitIdentity(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"
configuration:
  git:
    name: "O'Brien"
    email: "o.brien@example.invalid"
`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}

	got := m.ConfigurationPlan().RenderScript()
	want := "git config --global user.name 'O'\\''Brien'\n" +
		"git config --global user.email 'o.brien@example.invalid'"
	if got != want {
		t.Fatalf("RenderScript() = %q, want %q", got, want)
	}
}

func TestRenderScriptIsEmptyWithoutConfiguration(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}

	if got := m.ConfigurationPlan().RenderScript(); got != "" {
		t.Fatalf("RenderScript() = %q, want empty", got)
	}
}

func TestParseAutoSleepMinutes(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"
configuration:
  git:
    name: "Sriram R"
    email: "sriram@example.invalid"
  auto-sleep-minutes: 30
`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}
	if m.Configuration.AutoSleepMinutes == nil || *m.Configuration.AutoSleepMinutes != 30 {
		t.Fatalf("AutoSleepMinutes = %v, want 30", m.Configuration.AutoSleepMinutes)
	}

	mZero, err := manifest.Parse([]byte(`version: "1"
configuration:
  git:
    name: "Sriram R"
    email: "sriram@example.invalid"
  auto-sleep-minutes: 0
`))
	if err != nil {
		t.Fatalf("Parse(0) returned unexpected error: %v", err)
	}
	if mZero.Configuration.AutoSleepMinutes == nil || *mZero.Configuration.AutoSleepMinutes != 0 {
		t.Fatalf("AutoSleepMinutes = %v, want 0", mZero.Configuration.AutoSleepMinutes)
	}

	_, err = manifest.Parse([]byte(`version: "1"
configuration:
  git:
    name: "Sriram R"
    email: "sriram@example.invalid"
  auto-sleep-minutes: -5
`))
	if err == nil || !strings.Contains(err.Error(), "auto-sleep-minutes") {
		t.Fatalf("expected error for negative auto-sleep-minutes, got %v", err)
	}
}

func TestUpsertCredential(t *testing.T) {
	t.Parallel()

	// Empty input creates a valid version "1" manifest with the credential.
	created, err := manifest.UpsertCredential(nil, manifest.Credential{
		Name: "GH_TOKEN",
		Type: "pat",
		Path: "~/.config/hosted-orca/secrets/gh-token",
	})
	if err != nil {
		t.Fatalf("UpsertCredential(nil) error: %v", err)
	}
	parsedCreated, err := manifest.Parse(created)
	if err != nil {
		t.Fatalf("Parse(created) error: %v", err)
	}
	if len(parsedCreated.Credentials) != 1 || parsedCreated.Credentials[0].Path != "~/.config/hosted-orca/secrets/gh-token" {
		t.Fatalf("unexpected created credentials: %+v", parsedCreated.Credentials)
	}

	// Existing manifest preserves comments, toolchain, configuration, and adds path to unlinked entry + appends new entry.
	initial := []byte(`# Host manifest comment
version: "1"

toolchain:
  languages:
    go: "1.27.1"

configuration:
  git:
    name: "Ada"
    email: "ada@example.invalid"

credentials:
  - name: "OPENAI_API_KEY"
    type: "api-key"
`)
	step1, err := manifest.UpsertCredential(initial, manifest.Credential{
		Name: "OPENAI_API_KEY",
		Type: "api-key",
		Path: "~/.config/hosted-orca/secrets/openai-api-key",
	})
	if err != nil {
		t.Fatalf("UpsertCredential(existing entry) error: %v", err)
	}
	step2, err := manifest.UpsertCredential(step1, manifest.Credential{
		Name: "GH_TOKEN",
		Type: "pat",
		Path: "~/.config/hosted-orca/secrets/gh-token",
	})
	if err != nil {
		t.Fatalf("UpsertCredential(append entry) error: %v", err)
	}
	// Update existing path in-place.
	step3, err := manifest.UpsertCredential(step2, manifest.Credential{
		Name: "GH_TOKEN",
		Type: "pat",
		Path: "~/.config/hosted-orca/secrets/gh-token-v2",
	})
	if err != nil {
		t.Fatalf("UpsertCredential(update path) error: %v", err)
	}

	text := string(step3)
	if !strings.Contains(text, "# Host manifest comment") {
		t.Fatalf("expected comment to be preserved, got:\n%s", text)
	}
	parsed, err := manifest.Parse(step3)
	if err != nil {
		t.Fatalf("Parse(step3) error: %v", err)
	}
	if parsed.Toolchain == nil || parsed.Toolchain.Languages["go"] != "1.27.1" {
		t.Fatalf("expected toolchain preserved, got %+v", parsed.Toolchain)
	}
	if parsed.Configuration == nil || parsed.Configuration.Git == nil || parsed.Configuration.Git.Name != "Ada" {
		t.Fatalf("expected configuration preserved, got %+v", parsed.Configuration)
	}
	if len(parsed.Credentials) != 2 {
		t.Fatalf("len(Credentials) = %d, want 2", len(parsed.Credentials))
	}
	if parsed.Credentials[0].Path != "~/.config/hosted-orca/secrets/openai-api-key" {
		t.Fatalf("Credentials[0].Path = %q", parsed.Credentials[0].Path)
	}
	if parsed.Credentials[1].Path != "~/.config/hosted-orca/secrets/gh-token-v2" {
		t.Fatalf("Credentials[1].Path = %q", parsed.Credentials[1].Path)
	}
}
