package manifest_test

import (
	"strings"
	"testing"

	"github.com/hosted-orca/setup/manifest"
)

func TestParseValidToolchainSDKsHarnessesRun(t *testing.T) {
	t.Parallel()

	got, err := manifest.Parse([]byte(`version: "1"
toolchain:
  sdks:
    flutter: "3.44.2"
    android:
      platforms: ["35"]
      build-tools: ["35.0.0"]
  harnesses:
    claude-code: latest
    opencode: latest
  run:
    - "curl -fsSL https://example.invalid/install | sh"
`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}

	if got.Toolchain == nil {
		t.Fatalf("Toolchain is nil, want non-nil")
	}
	if got.Toolchain.SDKs == nil {
		t.Fatalf("Toolchain.SDKs is nil, want non-nil")
	}
	if got.Toolchain.SDKs.Flutter == nil || *got.Toolchain.SDKs.Flutter != "3.44.2" {
		t.Fatalf("Toolchain.SDKs.Flutter = %v, want %q", got.Toolchain.SDKs.Flutter, "3.44.2")
	}
	if got.Toolchain.SDKs.Android == nil {
		t.Fatalf("Toolchain.SDKs.Android is nil, want non-nil")
	}
	if len(got.Toolchain.SDKs.Android.Platforms) != 1 || got.Toolchain.SDKs.Android.Platforms[0] != "35" {
		t.Fatalf("Toolchain.SDKs.Android.Platforms = %v, want [35]", got.Toolchain.SDKs.Android.Platforms)
	}
	if len(got.Toolchain.SDKs.Android.BuildTools) != 1 || got.Toolchain.SDKs.Android.BuildTools[0] != "35.0.0" {
		t.Fatalf("Toolchain.SDKs.Android.BuildTools = %v, want [35.0.0]", got.Toolchain.SDKs.Android.BuildTools)
	}
	if got.Toolchain.Harnesses["claude-code"] != "latest" {
		t.Fatalf("Toolchain.Harnesses[claude-code] = %q, want %q", got.Toolchain.Harnesses["claude-code"], "latest")
	}
	if got.Toolchain.Harnesses["opencode"] != "latest" {
		t.Fatalf("Toolchain.Harnesses[opencode] = %q, want %q", got.Toolchain.Harnesses["opencode"], "latest")
	}
	if len(got.Toolchain.Run) != 1 || got.Toolchain.Run[0] != "curl -fsSL https://example.invalid/install | sh" {
		t.Fatalf("Toolchain.Run = %v, want one verbatim step", got.Toolchain.Run)
	}
}

func TestParseRejectsInvalidSDKs(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "flutter without pinned version",
			yaml: `version: "1"
toolchain:
  sdks:
    flutter: ""
`,
			wantErr: "flutter",
		},
		{
			name: "flutter with whitespace-only version",
			yaml: `version: "1"
toolchain:
  sdks:
    flutter: "   "
`,
			wantErr: "flutter",
		},
		{
			name: "unknown sdk key",
			yaml: `version: "1"
toolchain:
  sdks:
    xcode: "16.0"
`,
			wantErr: "xcode",
		},
		{
			name: "flutter with non-scalar version",
			yaml: `version: "1"
toolchain:
  sdks:
    flutter: ["3.44.2"]
`,
			wantErr: "unmarshal",
		},
		{
			name: "android with no platforms or build-tools",
			yaml: `version: "1"
toolchain:
  sdks:
    android: {}
`,
			wantErr: "android",
		},
		{
			name: "android with unknown key",
			yaml: `version: "1"
toolchain:
  sdks:
    android:
      platfoms: ["35"]
`,
			wantErr: "platfoms",
		},
		{
			name: "android with empty platform",
			yaml: `version: "1"
toolchain:
  sdks:
    android:
      platforms: ["", "35"]
`,
			wantErr: "platforms",
		},
		{
			name: "android with empty build-tool",
			yaml: `version: "1"
toolchain:
  sdks:
    android:
      build-tools: [""]
`,
			wantErr: "build-tools",
		},
		{
			name: "android as non-mapping value",
			yaml: `version: "1"
toolchain:
  sdks:
    android: "35"
`,
			wantErr: "unmarshal",
		},
		{
			name: "android platforms as non-list",
			yaml: `version: "1"
toolchain:
  sdks:
    android:
      platforms: "35"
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

func TestParseRejectsInvalidHarnesses(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "unknown harness name",
			yaml: `version: "1"
toolchain:
  harnesses:
    codex: latest
`,
			wantErr: "codex",
		},
		{
			name: "empty harness name",
			yaml: `version: "1"
toolchain:
  harnesses:
    "": latest
`,
			wantErr: "harness",
		},
		{
			name: "harness without version",
			yaml: `version: "1"
toolchain:
  harnesses:
    claude-code: ""
`,
			wantErr: "claude-code",
		},
		{
			name: "harness with whitespace-only version",
			yaml: `version: "1"
toolchain:
  harnesses:
    opencode: "   "
`,
			wantErr: "opencode",
		},
		{
			name: "harness with non-scalar version",
			yaml: `version: "1"
toolchain:
  harnesses:
    claude-code:
      version: latest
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

func TestParseRejectsInvalidRun(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		yaml    string
		wantErr string
	}{
		{
			name: "empty run step",
			yaml: `version: "1"
toolchain:
  run:
    - ""
`,
			wantErr: "run",
		},
		{
			name: "whitespace-only run step",
			yaml: `version: "1"
toolchain:
  run:
    - "   "
`,
			wantErr: "run",
		},
		{
			name: "run as non-list",
			yaml: `version: "1"
toolchain:
  run: "echo hi"
`,
			wantErr: "unmarshal",
		},
		{
			name: "run with non-string step",
			yaml: `version: "1"
toolchain:
  run:
    - { "echo": "hi" }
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

func TestToolchainPlanRendersFlutterInstallerStep(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"
toolchain:
  sdks:
    flutter: "3.44.2"
`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}

	got := m.ToolchainPlan().RenderScript()
	want := "curl -fsSL 'https://storage.googleapis.com/flutter_infra_release/releases/stable/linux/flutter_linux_3.44.2-stable.tar.xz' -o /tmp/flutter_linux_3.44.2-stable.tar.xz" +
		" && curl -fsSL 'https://storage.googleapis.com/flutter_infra_release/releases/stable/linux/flutter_linux_3.44.2-stable.tar.xz.sha256sum' -o /tmp/flutter_linux_3.44.2-stable.tar.xz.sha256sum" +
		" && (cd /tmp && sha256sum -c flutter_linux_3.44.2-stable.tar.xz.sha256sum)" +
		" && tar -xJf /tmp/flutter_linux_3.44.2-stable.tar.xz -C /opt" +
		" && rm -f /tmp/flutter_linux_3.44.2-stable.tar.xz /tmp/flutter_linux_3.44.2-stable.tar.xz.sha256sum" +
		" && ln -sf /opt/flutter/bin/flutter /usr/local/bin/flutter"
	if got != want {
		t.Fatalf("ToolchainPlan().RenderScript() = %q, want %q", got, want)
	}
}

func TestToolchainPlanRendersAndroidInstallerStep(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"
toolchain:
  sdks:
    android:
      platforms: ["35", "34"]
      build-tools: ["35.0.0"]
`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}

	got := m.ToolchainPlan().RenderScript()
	want := "apt-get update && apt-get install -y --no-install-recommends unzip default-jre-headless" +
		" && mkdir -p /opt/android-sdk/cmdline-tools" +
		" && curl -fsSL 'https://dl.google.com/android/repository/commandlinetools-linux-11076708_latest.zip' -o /tmp/cmdline-tools.zip" +
		" && unzip -q /tmp/cmdline-tools.zip -d /opt/android-sdk/cmdline-tools" +
		" && mv /opt/android-sdk/cmdline-tools/cmdline-tools /opt/android-sdk/cmdline-tools/latest" +
		" && rm -f /tmp/cmdline-tools.zip" +
		" && yes | /opt/android-sdk/cmdline-tools/latest/bin/sdkmanager --sdk_root=/opt/android-sdk --licenses" +
		" && /opt/android-sdk/cmdline-tools/latest/bin/sdkmanager --sdk_root=/opt/android-sdk --install 'platforms;android-35' 'platforms;android-34' 'build-tools;35.0.0'"
	if got != want {
		t.Fatalf("ToolchainPlan().RenderScript() = %q, want %q", got, want)
	}
}

func TestToolchainPlanRendersHarnessInstallSteps(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"
toolchain:
  harnesses:
    opencode: latest
    claude-code: 3.2.0
`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}

	got := m.ToolchainPlan().RenderScript()
	// Harnesses are sorted by name so output is deterministic.
	want := "npm install -g --no-audit --no-fund @anthropic-ai/claude-code@3.2.0\n" +
		"npm install -g --no-audit --no-fund opencode-ai@latest"
	if got != want {
		t.Fatalf("ToolchainPlan().RenderScript() = %q, want %q", got, want)
	}
}

func TestToolchainPlanPassesRunStepsVerbatim(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"
toolchain:
  run:
    - "curl -fsSL https://example.invalid/install | sh"
    - "echo done"
`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}

	got := m.ToolchainPlan().RenderScript()
	want := "curl -fsSL https://example.invalid/install | sh\necho done"
	if got != want {
		t.Fatalf("ToolchainPlan().RenderScript() = %q, want %q", got, want)
	}
}

func TestToolchainPlanCombinesSubKindsInOrder(t *testing.T) {
	t.Parallel()

	m, err := manifest.Parse([]byte(`version: "1"
toolchain:
  languages:
    go: "1.27.1"
  sdks:
    flutter: "3.44.2"
    android:
      platforms: ["35"]
      build-tools: ["35.0.0"]
  harnesses:
    opencode: latest
    claude-code: latest
  run:
    - "curl -fsSL https://example.invalid/install | sh"
`))
	if err != nil {
		t.Fatalf("Parse returned unexpected error: %v", err)
	}

	got := m.ToolchainPlan().RenderScript()
	want := "mise install go@1.27.1\n" +
		"mise lock\n" +
		"mise install --locked\n" +
		"curl -fsSL 'https://storage.googleapis.com/flutter_infra_release/releases/stable/linux/flutter_linux_3.44.2-stable.tar.xz' -o /tmp/flutter_linux_3.44.2-stable.tar.xz && curl -fsSL 'https://storage.googleapis.com/flutter_infra_release/releases/stable/linux/flutter_linux_3.44.2-stable.tar.xz.sha256sum' -o /tmp/flutter_linux_3.44.2-stable.tar.xz.sha256sum && (cd /tmp && sha256sum -c flutter_linux_3.44.2-stable.tar.xz.sha256sum) && tar -xJf /tmp/flutter_linux_3.44.2-stable.tar.xz -C /opt && rm -f /tmp/flutter_linux_3.44.2-stable.tar.xz /tmp/flutter_linux_3.44.2-stable.tar.xz.sha256sum && ln -sf /opt/flutter/bin/flutter /usr/local/bin/flutter\n" +
		"apt-get update && apt-get install -y --no-install-recommends unzip default-jre-headless && mkdir -p /opt/android-sdk/cmdline-tools && curl -fsSL 'https://dl.google.com/android/repository/commandlinetools-linux-11076708_latest.zip' -o /tmp/cmdline-tools.zip && unzip -q /tmp/cmdline-tools.zip -d /opt/android-sdk/cmdline-tools && mv /opt/android-sdk/cmdline-tools/cmdline-tools /opt/android-sdk/cmdline-tools/latest && rm -f /tmp/cmdline-tools.zip && yes | /opt/android-sdk/cmdline-tools/latest/bin/sdkmanager --sdk_root=/opt/android-sdk --licenses && /opt/android-sdk/cmdline-tools/latest/bin/sdkmanager --sdk_root=/opt/android-sdk --install 'platforms;android-35' 'build-tools;35.0.0'\n" +
		"npm install -g --no-audit --no-fund @anthropic-ai/claude-code@latest\n" +
		"npm install -g --no-audit --no-fund opencode-ai@latest\n" +
		"curl -fsSL https://example.invalid/install | sh"
	if got != want {
		t.Fatalf("ToolchainPlan().RenderScript() = %q, want %q", got, want)
	}
}

func TestToolchainPlanIsEmptyWithoutSDKsHarnessesOrRun(t *testing.T) {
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
