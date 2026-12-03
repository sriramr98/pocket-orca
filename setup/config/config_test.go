package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hosted-orca/setup/config"
)

func TestRenderControllerFlyTOMLMatchesContract(t *testing.T) {
	t.Parallel()

	got := config.RenderControllerFlyTOML("sin")

	required := []string{
		`primary_region = "sin"`,
		`dockerfile = "Dockerfile"`,
		`PORT = "8080"`,
		`CONTROLLER_DATA_DIR = "/data"`,
		`[http_service]`,
		`internal_port = 8080`,
		`force_https = true`,
		`auto_stop_machines = "stop"`,
		`auto_start_machines = true`,
		`min_machines_running = 0`,
		`size = "shared-cpu-1x"`,
		`memory = "256mb"`,
		`source = "controller_data"`,
		`destination = "/data"`,
		`policy = "on-failure"`,
	}
	for _, needle := range required {
		if !strings.Contains(got, needle) {
			t.Fatalf("controller fly.toml missing %q:\n%s", needle, got)
		}
	}
}

func TestRenderHostFlyTOMLHasNoPublicServices(t *testing.T) {
	t.Parallel()

	got := config.RenderHostFlyTOML("sin")

	required := []string{
		`primary_region = "sin"`,
		`dockerfile = "Dockerfile"`,
		`size = "shared-cpu-2x"`,
		`memory = "4gb"`,
		`source = "orca_data"`,
		`destination = "/data"`,
		`policy = "on-failure"`,
	}
	for _, needle := range required {
		if !strings.Contains(got, needle) {
			t.Fatalf("host fly.toml missing %q:\n%s", needle, got)
		}
	}

	forbidden := []string{
		`[http_service]`,
		`[[services]]`,
		`force_https`,
		`internal_port`,
	}
	for _, needle := range forbidden {
		if strings.Contains(got, needle) {
			t.Fatalf("host fly.toml must not define public service %q:\n%s", needle, got)
		}
	}
}

func TestRepoDeploymentFilesMatchGeneratedContracts(t *testing.T) {
	t.Parallel()

	repoRoot := filepath.Clean(filepath.Join("..", ".."))

	ctrlTOML, err := os.ReadFile(filepath.Join(repoRoot, "controller", "fly.toml"))
	if err != nil {
		t.Fatalf("read controller/fly.toml: %v", err)
	}
	if string(ctrlTOML) != config.RenderControllerFlyTOML("sin") {
		t.Fatalf("controller/fly.toml does not match RenderControllerFlyTOML(\"sin\")")
	}

	hostTOML, err := os.ReadFile(filepath.Join(repoRoot, "host", "fly.toml"))
	if err != nil {
		t.Fatalf("read host/fly.toml: %v", err)
	}
	if string(hostTOML) != config.RenderHostFlyTOML("sin") {
		t.Fatalf("host/fly.toml does not match RenderHostFlyTOML(\"sin\")")
	}

	ctrlDockerfile, err := os.ReadFile(filepath.Join(repoRoot, "controller", "Dockerfile"))
	if err != nil {
		t.Fatalf("read controller/Dockerfile: %v", err)
	}
	content := string(ctrlDockerfile)
	for _, needle := range []string{
		"GOOS=linux GOARCH=amd64",
		"./cmd/controller",
		"ca-certificates",
		"CONTROLLER_DATA_DIR=/data",
		"PORT=8080",
		"EXPOSE 8080",
	} {
		if !strings.Contains(content, needle) {
			t.Fatalf("controller/Dockerfile missing %q", needle)
		}
	}
}

func TestValidateRegionScopesToSinAndOptionalBom(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		input string
		want  string
	}{
		{input: "", want: "sin"},
		{input: " sin ", want: "sin"},
		{input: "BOM", want: "bom"},
	} {
		got, err := config.ValidateRegion(tc.input)
		if err != nil {
			t.Fatalf("ValidateRegion(%q) unexpected error: %v", tc.input, err)
		}
		if got != tc.want {
			t.Fatalf("ValidateRegion(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}

	for _, bad := range []string{"iad", "fra", "nrt"} {
		if _, err := config.ValidateRegion(bad); err == nil {
			t.Fatalf("ValidateRegion(%q) expected error for unsupported region", bad)
		}
	}
}
