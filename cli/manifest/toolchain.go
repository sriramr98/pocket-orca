package manifest

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
)

// ToolchainPlan is the pure, provider-neutral set of image build steps the
// Host CLI bakes into the Orca Host image to realize a Toolchain. It is
// deterministic and carries no provider-specific fields.
type ToolchainPlan struct {
	Steps []string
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

// RenderScript renders the plan as a POSIX shell script the Host CLI bakes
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
