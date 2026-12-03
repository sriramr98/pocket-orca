package manifest_test

import (
	"strings"
	"testing"

	"github.com/hosted-orca/setup/manifest"
)

func TestParseValidToolchainLanguages(t *testing.T) {
	t.Parallel()

	got, err := manifest.Parse([]byte(`version: "1"
toolchain:
  languages:
    go: "1.27.1"
    node: "22"
`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}

	if got.Toolchain == nil {
		t.Fatalf("Toolchain is nil, want non-nil")
	}
	if got.Toolchain.Languages == nil {
		t.Fatalf("Toolchain.Languages is nil, want non-nil")
	}
	if got.Toolchain.Languages["go"] != "1.27.1" {
		t.Fatalf("Toolchain.Languages[go] = %q, want %q", got.Toolchain.Languages["go"], "1.27.1")
	}
	if got.Toolchain.Languages["node"] != "22" {
		t.Fatalf("Toolchain.Languages[node] = %q, want %q", got.Toolchain.Languages["node"], "22")
	}
}

func TestParseAcceptsEmptyToolchain(t *testing.T) {
	t.Parallel()

	got, err := manifest.Parse([]byte(`version: "1"
toolchain:
  languages: {}
`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}
	if got.Toolchain == nil {
		t.Fatalf("Toolchain is nil, want non-nil")
	}
	if len(got.Toolchain.Languages) != 0 {
		t.Fatalf("Toolchain.Languages has %d entries, want 0", len(got.Toolchain.Languages))
	}
}

func TestParseRejectsInvalidToolchain(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "language without pinned version",
			yaml: `version: "1"
toolchain:
  languages:
    go: ""
`,
			wantErr: "go",
		},
		{
			name: "language with whitespace-only version",
			yaml: `version: "1"
toolchain:
  languages:
    go: "   "
`,
			wantErr: "go",
		},
		{
			name: "empty language name",
			yaml: `version: "1"
toolchain:
  languages:
    "": "1.27.1"
`,
			wantErr: "language",
		},
		{
			name: "unknown toolchain key",
			yaml: `version: "1"
toolchain:
  languagez:
    go: "1.27.1"
`,
			wantErr: "languagez",
		},
		{
			name: "unknown languages value shape",
			yaml: `version: "1"
toolchain:
  languages:
    go:
      version: "1.27.1"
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

func TestToolchainPlanRendersMiseInstallSteps(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"
toolchain:
  languages:
    node: "22"
    go: "1.27.1"
`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}

	got := m.ToolchainPlan().RenderScript()
	// Keys are sorted so output is deterministic regardless of declaration order.
	want := "mise install go@1.27.1\n" +
		"mise install node@22\n" +
		"mise lock\n" +
		"mise install --locked"
	if got != want {
		t.Fatalf("ToolchainPlan().RenderScript() = %q, want %q", got, want)
	}
}

func TestToolchainPlanPinsVersionsViaMiseLockfile(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"
toolchain:
  languages:
    go: "1.27.1"
`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}

	got := m.ToolchainPlan().RenderScript()
	if !strings.Contains(got, "mise lock") {
		t.Fatalf("RenderScript() = %q, want it to pin resolved versions via \"mise lock\"", got)
	}
	if !strings.Contains(got, "mise install --locked") {
		t.Fatalf("RenderScript() = %q, want it to re-install from the lockfile via \"mise install --locked\"", got)
	}
}

func TestToolchainPlanIsEmptyWithoutToolchain(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}

	if steps := m.ToolchainPlan().Steps; len(steps) != 0 {
		t.Fatalf("ToolchainPlan().Steps = %v, want empty", steps)
	}
	if got := m.ToolchainPlan().RenderScript(); got != "" {
		t.Fatalf("ToolchainPlan().RenderScript() = %q, want empty", got)
	}
}

func TestToolchainPlanIsEmptyWithoutLanguages(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"
toolchain:
  languages: {}
`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}

	if got := m.ToolchainPlan().RenderScript(); got != "" {
		t.Fatalf("ToolchainPlan().RenderScript() = %q, want empty", got)
	}
}
