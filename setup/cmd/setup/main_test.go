package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hosted-orca/setup/flyapi"
	"github.com/hosted-orca/setup/installer"
)

type cliFakeRunner struct {
	commands []installer.CommandSpec
	handler  func(spec installer.CommandSpec, stdin string) (string, string, error)
}

func (r *cliFakeRunner) Run(_ context.Context, spec installer.CommandSpec) (string, string, error) {
	var stdinText string
	if spec.Stdin != nil {
		raw, err := io.ReadAll(spec.Stdin)
		if err != nil {
			return "", "", err
		}
		stdinText = string(raw)
	}
	r.commands = append(r.commands, spec)
	if r.handler != nil {
		return r.handler(spec, stdinText)
	}
	return "", "", nil
}

func TestRunCLIResolvesFlyTokenViaCLIAndProvisionsInstallation(t *testing.T) {
	t.Parallel()

	flyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fly-cli-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/regions":
			_, _ = w.Write([]byte(`{"regions":[{"code":"sin","deprecated":false}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/ctrl-cli":
			_, _ = w.Write([]byte(`{"name":"ctrl-cli","hostname":"ctrl-cli.fly.dev"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-cli":
			_, _ = w.Write([]byte(`{"name":"host-cli"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/ctrl-cli/volumes":
			_, _ = w.Write([]byte(`[{"id":"vol_c","name":"controller_data","region":"sin","size_gb":1,"state":"created"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-cli/volumes":
			_, _ = w.Write([]byte(`[{"id":"vol_h","name":"orca_data","region":"sin","size_gb":40,"state":"created"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-cli/machines":
			_, _ = w.Write([]byte(`[{"id":"mach_h","region":"sin","state":"started","config":{"image":"img:1","mounts":[{"volume":"vol_h","path":"/data"}]}}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer flyServer.Close()

	runner := &cliFakeRunner{
		handler: func(spec installer.CommandSpec, _ string) (string, string, error) {
			joined := strings.Join(spec.Args, " ")
			if spec.Name == "fly" && joined == "auth token" {
				return "fly-cli-token\n", "", nil
			}
			if spec.Name == "fly" && strings.HasPrefix(joined, "tokens create deploy ") {
				return "FlyV1 fm2_host\n", "", nil
			}
			if strings.Contains(joined, "orca-ide auth status --json") {
				return `{"signedIn":true}`, "", nil
			}
			if strings.Contains(joined, "orca-ide pair --mobile --relay --json") {
				return `{"pairingUrl":"orca://pair?code=cli-test"}`, "", nil
			}
			return "", "", nil
		},
	}

	var out, errOut bytes.Buffer
	err := runCLI(
		context.Background(),
		[]string{
			"-controller-app", "ctrl-cli",
			"-host-app", "host-cli",
			"-repo-root", filepath.Clean(filepath.Join("..", "..")),
		},
		func(string) string { return "" },
		strings.NewReader("\n"),
		&out,
		&errOut,
		runner,
		func(token string) installer.FlyClient {
			return flyapi.NewClient(flyapi.Config{
				APIToken:   token,
				BaseURL:    flyServer.URL,
				HTTPClient: flyServer.Client(),
			})
		},
	)
	if err != nil {
		t.Fatalf("runCLI error: %v", err)
	}

	output := out.String()
	if !strings.Contains(output, "=== Controller Pairing ===") {
		t.Fatalf("expected Controller Pairing output:\n%s", output)
	}
	if !strings.Contains(output, "orca://pair?code=cli-test") {
		t.Fatalf("expected Orca Pairing URL in output:\n%s", output)
	}
}

func TestRunCLIRejectsMalformedManifest(t *testing.T) {
	t.Parallel()

	badManifest := filepath.Join(t.TempDir(), "host.yaml")
	if err := os.WriteFile(badManifest, []byte("configuration:\n  git:\n    name: \"Sriram R\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	err := runCLI(
		context.Background(),
		[]string{"-manifest", badManifest},
		func(string) string { return "" },
		strings.NewReader(""),
		&out,
		&errOut,
		&cliFakeRunner{},
		nil,
	)
	if err == nil || !strings.Contains(err.Error(), "version") {
		t.Fatalf("expected missing version error for malformed manifest, got %v", err)
	}
}

func TestRunCLIAppliesManifestConfiguration(t *testing.T) {
	t.Parallel()

	hostManifest := filepath.Join(t.TempDir(), "host.yaml")
	if err := os.WriteFile(hostManifest, []byte(`version: "1"
configuration:
  git:
    name: "Sriram R"
    email: "sriram@example.invalid"
  dotfiles: "https://github.com/owner/dotfiles"
`), 0o600); err != nil {
		t.Fatal(err)
	}

	flyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer cli-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/platform/regions":
			_, _ = w.Write([]byte(`{"regions":[{"code":"sin","deprecated":false}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/ctrl-cfg":
			_, _ = w.Write([]byte(`{"name":"ctrl-cfg","hostname":"ctrl-cfg.fly.dev"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-cfg":
			_, _ = w.Write([]byte(`{"name":"host-cfg"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/ctrl-cfg/volumes":
			_, _ = w.Write([]byte(`[{"id":"vol_c","name":"controller_data","region":"sin","size_gb":1,"state":"created"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-cfg/volumes":
			_, _ = w.Write([]byte(`[{"id":"vol_h","name":"orca_data","region":"sin","size_gb":40,"state":"created"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/host-cfg/machines":
			_, _ = w.Write([]byte(`[{"id":"mach_h","region":"sin","state":"started","config":{"image":"img:1","mounts":[{"volume":"vol_h","path":"/data"}]}}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer flyServer.Close()

	runner := &cliFakeRunner{
		handler: func(spec installer.CommandSpec, _ string) (string, string, error) {
			joined := strings.Join(spec.Args, " ")
			if spec.Name == "fly" && joined == "auth token" {
				return "cli-token\n", "", nil
			}
			if spec.Name == "fly" && strings.HasPrefix(joined, "tokens create deploy ") {
				return "FlyV1 fm2_host\n", "", nil
			}
			return "", "", nil
		},
	}

	var out, errOut bytes.Buffer
	err := runCLI(
		context.Background(),
		[]string{
			"-controller-app", "ctrl-cfg",
			"-host-app", "host-cfg",
			"-repo-root", filepath.Clean(filepath.Join("..", "..")),
			"-skip-host-bootstrap",
			"-manifest", hostManifest,
		},
		func(string) string { return "" },
		strings.NewReader(""),
		&out,
		&errOut,
		runner,
		func(token string) installer.FlyClient {
			return flyapi.NewClient(flyapi.Config{
				APIToken:   token,
				BaseURL:    flyServer.URL,
				HTTPClient: flyServer.Client(),
			})
		},
	)
	if err != nil {
		t.Fatalf("runCLI error: %v", err)
	}

	var applied bool
	for _, spec := range runner.commands {
		joined := strings.Join(spec.Args, " ")
		if strings.Contains(joined, "ssh console") &&
			strings.Contains(joined, "git config --global user.name") &&
			strings.Contains(joined, "Sriram R") {
			applied = true
		}
	}
	if !applied {
		t.Fatalf("expected runCLI to apply manifest Configuration over ssh console")
	}
}

func TestRunCLIPromptsForMissingAppNamesAndDetectsRepoRoot(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, "controller"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tmp, "host"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "controller", "fly.toml"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "host", "fly.toml"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(tmp, "setup")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	if got := resolveRepoRoot("", sub); got != tmp {
		t.Fatalf("expected parent repo root %q from %q, got %q", tmp, sub, got)
	}

	var out, errOut bytes.Buffer
	err := runCLI(
		context.Background(),
		[]string{"-skip-host-bootstrap"},
		func(string) string { return "" },
		strings.NewReader("\n"), // empty controller app fails cleanly
		&out,
		&errOut,
		&cliFakeRunner{},
		nil,
	)
	if err == nil {
		t.Fatalf("expected error when app name is empty")
	}

	out.Reset()
	errOut.Reset()
	err = runCLI(
		context.Background(),
		[]string{
			"-controller-app", "ctrl-cli",
			"-host-app", "host-cli",
			"-region", "iad",
			"-fly-token", "tok",
			"-skip-host-bootstrap",
		},
		func(string) string { return "" },
		strings.NewReader(""),
		&out,
		&errOut,
		&cliFakeRunner{},
		nil,
	)
	if err == nil || !strings.Contains(err.Error(), "unsupported Fly region") {
		t.Fatalf("expected unsupported Fly region error for -region iad, got %v", err)
	}

	out.Reset()
	errOut.Reset()
	err = runCLI(
		context.Background(),
		[]string{
			"-controller-app", "ctrl-cli",
			"-host-app", "host-cli",
			"-host-volume-gb", "0",
			"-fly-token", "tok",
			"-skip-host-bootstrap",
		},
		func(string) string { return "" },
		strings.NewReader(""),
		&out,
		&errOut,
		&cliFakeRunner{},
		nil,
	)
	if err == nil || !strings.Contains(err.Error(), "greater than 0 GB") {
		t.Fatalf("expected invalid volume size error for -host-volume-gb 0, got %v", err)
	}
}
