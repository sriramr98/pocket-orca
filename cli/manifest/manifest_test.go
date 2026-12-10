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
