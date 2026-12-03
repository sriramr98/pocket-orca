package manifest_test

import (
	"strings"
	"testing"

	"github.com/hosted-orca/setup/manifest"
)

func TestToolchainFingerprintEmptyWithoutToolchain(t *testing.T) {
	t.Parallel()

	for name, yaml := range map[string]string{
		"no toolchain": `version: "1"`,
		"empty toolchain": `version: "1"
toolchain:
  languages: {}`,
	} {
		m, err := manifest.Parse([]byte(yaml))
		if err != nil {
			t.Fatalf("Parse(%s) unexpected error: %v", name, err)
		}
		if got := m.ToolchainFingerprint(); got != "" {
			t.Fatalf("ToolchainFingerprint(%s) = %q, want empty", name, got)
		}
	}
}

func TestToolchainFingerprintIsStableAndDistinguishesToolchain(t *testing.T) {
	t.Parallel()

	const toolchain = `version: "1"
toolchain:
  languages:
    go: "1.27.1"
    node: "22"
  harnesses:
    opencode: latest
`

	a, err := manifest.Parse([]byte(toolchain))
	if err != nil {
		t.Fatalf("Parse unexpected error: %v", err)
	}
	b, err := manifest.Parse([]byte(toolchain))
	if err != nil {
		t.Fatalf("Parse unexpected error: %v", err)
	}

	fpA := a.ToolchainFingerprint()
	if fpA == "" {
		t.Fatalf("ToolchainFingerprint() = %q, want non-empty for a non-empty toolchain", fpA)
	}
	if fpB := b.ToolchainFingerprint(); fpB != fpA {
		t.Fatalf("ToolchainFingerprint() is not stable: %q != %q", fpB, fpA)
	}

	changed, err := manifest.Parse([]byte(`version: "1"
toolchain:
  languages:
    go: "1.27.1"
    node: "22"
  harnesses:
    opencode: latest
    claude-code: latest
`))
	if err != nil {
		t.Fatalf("Parse unexpected error: %v", err)
	}
	if changed.ToolchainFingerprint() == fpA {
		t.Fatalf("ToolchainFingerprint() did not change when the toolchain changed")
	}
}

func TestToolchainFingerprintIgnoresConfiguration(t *testing.T) {
	t.Parallel()

	const common = `toolchain:
  languages:
    go: "1.27.1"
`
	withGitA := `version: "1"
` + common + `configuration:
  git:
    name: "Sriram R"
    email: "sriram@example.invalid"
`
	withGitB := `version: "1"
` + common + `configuration:
  git:
    name: "Someone Else"
    email: "other@example.invalid"
`

	a, err := manifest.Parse([]byte(withGitA))
	if err != nil {
		t.Fatalf("Parse unexpected error: %v", err)
	}
	b, err := manifest.Parse([]byte(withGitB))
	if err != nil {
		t.Fatalf("Parse unexpected error: %v", err)
	}

	if a.ToolchainFingerprint() != b.ToolchainFingerprint() {
		t.Fatalf("ToolchainFingerprint() changed when only Configuration changed: %q != %q",
			a.ToolchainFingerprint(), b.ToolchainFingerprint())
	}
}

func TestRenderDockerfileReturnsBaseWhenEmpty(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"
toolchain:
  languages: {}`))
	if err != nil {
		t.Fatalf("Parse unexpected error: %v", err)
	}

	const base = "FROM debian:bookworm-slim\n"
	if got := m.ToolchainPlan().RenderDockerfile(base); got != base {
		t.Fatalf("RenderDockerfile() = %q, want base unchanged %q", got, base)
	}
}

func TestRenderDockerfileBakesMiseThenToolchainSteps(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"
toolchain:
  languages:
    go: "1.27.1"
    node: "22"
`))
	if err != nil {
		t.Fatalf("Parse unexpected error: %v", err)
	}

	const base = "FROM debian:bookworm-slim\n"
	got := m.ToolchainPlan().RenderDockerfile(base)

	want := "FROM debian:bookworm-slim\n" +
		"\n" +
		"# Install mise, the version manager that pins each declared language.\n" +
		"RUN curl -fsSL https://mise.run | MISE_INSTALL_PATH=/usr/local/bin/mise sh\n" +
		"ENV MISE_DATA_DIR=/opt/mise\n" +
		"\n" +
		"# Bake the declared Toolchain into the image.\n" +
		"RUN mise install go@1.27.1\n" +
		"RUN mise install node@22\n" +
		"RUN mise lock\n" +
		"RUN mise install --locked\n"
	if got != want {
		t.Fatalf("RenderDockerfile() = %q, want %q", got, want)
	}
}

func TestRenderDockerfileBakesRunStepsVerbatim(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"
toolchain:
  run:
    - "curl -fsSL https://example.invalid/install | sh"
`))
	if err != nil {
		t.Fatalf("Parse unexpected error: %v", err)
	}

	got := m.ToolchainPlan().RenderDockerfile("FROM base\n")
	if !strings.Contains(got, "RUN curl -fsSL https://mise.run") {
		t.Fatalf("RenderDockerfile() missing mise install:\n%s", got)
	}
	if !strings.Contains(got, "RUN curl -fsSL https://example.invalid/install | sh") {
		t.Fatalf("RenderDockerfile() missing run step:\n%s", got)
	}
}
