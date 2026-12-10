package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hosted-orca/cli/installer"
	"github.com/hosted-orca/cli/manifest"
)

type gitConfigFakeRunner struct {
	name  string
	email string
}

func (g gitConfigFakeRunner) Run(_ context.Context, spec installer.CommandSpec) (string, string, error) {
	if spec.Name == "git" && len(spec.Args) == 3 && spec.Args[0] == "config" && spec.Args[1] == "--get" {
		switch spec.Args[2] {
		case "user.name":
			return g.name + "\n", "", nil
		case "user.email":
			return g.email + "\n", "", nil
		}
	}
	return "", "", nil
}

func TestInitYesFlagWritesValidDefaultManifest(t *testing.T) {
	t.Parallel()

	homeDir := t.TempDir()
	manifestPath := filepath.Join(t.TempDir(), "host.yaml")
	var out bytes.Buffer
	err := runCLI(context.Background(), []string{"init", "--yes", "--manifest", manifestPath}, cliDeps{
		getenv:  func(string) string { return "" },
		stdin:   strings.NewReader(""),
		stdout:  &out,
		stderr:  &out,
		homeDir: homeDir,
	})
	if err != nil {
		t.Fatalf("init --yes failed: %v", err)
	}

	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	parsed, err := manifest.Parse(raw)
	if err != nil {
		t.Fatalf("manifest.Parse failed: %v\n%s", err, string(raw))
	}
	if parsed.Toolchain == nil || parsed.Toolchain.Harnesses["claude-code"] != "latest" {
		t.Fatalf("expected default claude-code harness, got %+v", parsed.Toolchain)
	}
	if parsed.Configuration == nil || parsed.Configuration.Git == nil {
		t.Fatalf("expected default configuration.git, got %+v", parsed.Configuration)
	}
	if !strings.Contains(string(raw), "# languages:") || !strings.Contains(string(raw), "# credentials:") {
		t.Fatalf("expected customization guidance comments in YAML:\n%s", string(raw))
	}
}

func TestInitInteractiveWritesSecretFilesAndManifestPaths(t *testing.T) {
	t.Parallel()

	homeDir := t.TempDir()
	manifestPath := filepath.Join(t.TempDir(), "nested", "host.yaml")
	answers := strings.Join([]string{
		"claude-code,opencode",
		"sk-ant-test-secret",
		"OPENAI_API_KEY",
		"sk-openai-test-secret",
		"Ada Lovelace",
		"ada@example.com",
		"github_pat_test_secret",
	}, "\n") + "\n"

	var out bytes.Buffer
	err := runCLI(context.Background(), []string{"init", "--manifest", manifestPath}, cliDeps{
		getenv:  func(string) string { return "" },
		stdin:   strings.NewReader(answers),
		stdout:  &out,
		stderr:  &out,
		homeDir: homeDir,
	})
	if err != nil {
		t.Fatalf("interactive init failed: %v\noutput:\n%s", err, out.String())
	}

	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	for _, secretVal := range []string{"sk-ant-test-secret", "sk-openai-test-secret", "github_pat_test_secret"} {
		if strings.Contains(string(raw), secretVal) {
			t.Fatalf("host.yaml must not contain plaintext secret %q", secretVal)
		}
	}

	parsed, err := manifest.Parse(raw)
	if err != nil {
		t.Fatalf("manifest.Parse failed: %v\n%s", err, string(raw))
	}
	if parsed.Toolchain == nil ||
		parsed.Toolchain.Harnesses["claude-code"] != "latest" ||
		parsed.Toolchain.Harnesses["opencode"] != "latest" {
		t.Fatalf("unexpected harnesses: %+v", parsed.Toolchain)
	}
	if parsed.Configuration == nil || parsed.Configuration.Git == nil ||
		parsed.Configuration.Git.Name != "Ada Lovelace" || parsed.Configuration.Git.Email != "ada@example.com" {
		t.Fatalf("unexpected git config: %+v", parsed.Configuration)
	}
	if len(parsed.Credentials) != 3 {
		t.Fatalf("expected 3 credentials, got %+v", parsed.Credentials)
	}

	wantFiles := map[string]string{
		"anthropic-api-key": "sk-ant-test-secret",
		"openai-api-key":    "sk-openai-test-secret",
		"gh-token":          "github_pat_test_secret",
	}
	for filename, wantContent := range wantFiles {
		fullPath := filepath.Join(homeDir, ".config", "hosted-orca", "secrets", filename)
		info, err := os.Stat(fullPath)
		if err != nil {
			t.Fatalf("missing secret file %s: %v", fullPath, err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("secret file %s mode = %o, want 0600", fullPath, perm)
		}
		data, err := os.ReadFile(fullPath)
		if err != nil {
			t.Fatalf("read secret file %s: %v", fullPath, err)
		}
		if strings.TrimSpace(string(data)) != wantContent {
			t.Fatalf("secret file %s = %q, want %q", fullPath, strings.TrimSpace(string(data)), wantContent)
		}
	}
}

func TestInitInteractiveSkipsSecrets(t *testing.T) {
	t.Parallel()

	homeDir := t.TempDir()
	manifestPath := filepath.Join(t.TempDir(), "host.yaml")
	answers := strings.Join([]string{
		"claude-code",
		"",
		"Grace Hopper",
		"grace@example.com",
		"",
	}, "\n") + "\n"

	var out bytes.Buffer
	err := runCLI(context.Background(), []string{"init", "--manifest", manifestPath}, cliDeps{
		getenv:  func(string) string { return "" },
		stdin:   strings.NewReader(answers),
		stdout:  &out,
		stderr:  &out,
		homeDir: homeDir,
	})
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}

	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	parsed, err := manifest.Parse(raw)
	if err != nil {
		t.Fatalf("manifest.Parse failed: %v\n%s", err, string(raw))
	}
	if len(parsed.Credentials) != 0 {
		t.Fatalf("expected no credentials when skipped, got %+v", parsed.Credentials)
	}
	if !strings.Contains(string(raw), "# credentials:") {
		t.Fatalf("expected commented credentials guidance:\n%s", string(raw))
	}
}

func TestInitExistingFileOverwritePrompt(t *testing.T) {
	t.Parallel()

	homeDir := t.TempDir()
	manifestPath := filepath.Join(t.TempDir(), "host.yaml")
	if err := os.WriteFile(manifestPath, []byte("old-content"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}

	var out bytes.Buffer
	if err := runCLI(context.Background(), []string{"init", "--manifest", manifestPath}, cliDeps{
		getenv:  func(string) string { return "" },
		stdin:   strings.NewReader("n\n"),
		stdout:  &out,
		stderr:  &out,
		homeDir: homeDir,
	}); err != nil {
		t.Fatalf("init decline overwrite failed: %v", err)
	}
	data, _ := os.ReadFile(manifestPath)
	if string(data) != "old-content" {
		t.Fatalf("expected existing file kept on n, got %q", string(data))
	}

	out.Reset()
	if err := runCLI(context.Background(), []string{"init", "--yes", "--manifest", manifestPath}, cliDeps{
		getenv:  func(string) string { return "" },
		stdin:   strings.NewReader(""),
		stdout:  &out,
		stderr:  &out,
		homeDir: homeDir,
	}); err != nil {
		t.Fatalf("init --yes existing file failed: %v", err)
	}
	data, _ = os.ReadFile(manifestPath)
	if string(data) != "old-content" || !strings.Contains(out.String(), "--force") {
		t.Fatalf("expected file kept with --force hint, got data=%q out=%q", string(data), out.String())
	}

	out.Reset()
	if err := runCLI(context.Background(), []string{"init", "--manifest", manifestPath}, cliDeps{
		getenv:  func(string) string { return "" },
		stdin:   strings.NewReader("y\n"),
		stdout:  &out,
		stderr:  &out,
		homeDir: homeDir,
	}); err != nil {
		t.Fatalf("init confirm overwrite failed: %v", err)
	}
	data, _ = os.ReadFile(manifestPath)
	if string(data) == "old-content" {
		t.Fatal("expected file overwritten on y")
	}

	if err := os.WriteFile(manifestPath, []byte("old-content"), 0o644); err != nil {
		t.Fatalf("re-seed file: %v", err)
	}
	if err := runCLI(context.Background(), []string{"init", "--yes", "--force", "--manifest", manifestPath}, cliDeps{
		getenv:  func(string) string { return "" },
		stdin:   strings.NewReader(""),
		stdout:  &out,
		stderr:  &out,
		homeDir: homeDir,
	}); err != nil {
		t.Fatalf("init --yes --force failed: %v", err)
	}
	data, _ = os.ReadFile(manifestPath)
	if _, err := manifest.Parse(data); err != nil {
		t.Fatalf("expected valid manifest after --force overwrite: %v", err)
	}
}

func TestInitAutoDetectsGitIdentityDefaults(t *testing.T) {
	t.Parallel()

	homeDir := t.TempDir()
	manifestPath := filepath.Join(t.TempDir(), "host.yaml")
	var out bytes.Buffer
	err := runCLI(context.Background(), []string{"init", "--yes", "--manifest", manifestPath}, cliDeps{
		getenv:  func(string) string { return "" },
		stdin:   strings.NewReader(""),
		stdout:  &out,
		stderr:  &out,
		runner:  gitConfigFakeRunner{name: "Grace Hopper", email: "grace@example.com"},
		homeDir: homeDir,
	})
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}

	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	parsed, err := manifest.Parse(raw)
	if err != nil {
		t.Fatalf("manifest.Parse failed: %v", err)
	}
	if parsed.Configuration == nil || parsed.Configuration.Git == nil {
		t.Fatal("expected configuration.git")
	}
	if parsed.Configuration.Git.Name != "Grace Hopper" || parsed.Configuration.Git.Email != "grace@example.com" {
		t.Fatalf("unexpected detected git identity: %+v", parsed.Configuration.Git)
	}
}
