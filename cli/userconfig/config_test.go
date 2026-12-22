package userconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadSaveAndResolve(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "hosted-orca", "config.json")
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load missing file: %v", err)
	}
	if _, err := cfg.Resolve(""); err == nil {
		t.Fatal("expected error resolving from empty config")
	}

	cfg.Put(Installation{
		Name:             "orca-a1b2c3",
		ControllerApp:    "orca-a1b2c3-controller",
		ControllerURL:    "https://orca-a1b2c3-controller.fly.dev",
		HostApp:          "orca-a1b2c3-host",
		OrgSlug:          "personal",
		Region:           "sin",
		HostVolumeSizeGB: 5,
		ManifestPath:     "/tmp/host.yaml",
	})
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	reloaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load saved file: %v", err)
	}
	inst, err := reloaded.Resolve("")
	if err != nil {
		t.Fatalf("Resolve default: %v", err)
	}
	if inst.ControllerApp != "orca-a1b2c3-controller" || inst.HostApp != "orca-a1b2c3-host" {
		t.Fatalf("unexpected resolved installation: %+v", inst)
	}

	reloaded.Put(Installation{
		Name:          "work",
		ControllerApp: "work-controller",
		HostApp:       "work-host",
	})
	if err := reloaded.Use("orca-a1b2c3"); err != nil {
		t.Fatalf("Use: %v", err)
	}
	if reloaded.Current != "orca-a1b2c3" {
		t.Fatalf("expected current orca-a1b2c3, got %q", reloaded.Current)
	}

	reloaded.Remove("orca-a1b2c3")
	if reloaded.Current != "work" {
		t.Fatalf("expected fallback current work, got %q", reloaded.Current)
	}
}

func TestGenerateNameAndDeriveAppNames(t *testing.T) {
	t.Parallel()

	name, err := GenerateName()
	if err != nil {
		t.Fatalf("GenerateName: %v", err)
	}
	if !strings.HasPrefix(name, "orca-") || len(name) != len("orca-")+6 {
		t.Fatalf("unexpected generated name %q", name)
	}

	ctrl, host := DeriveAppNames(name)
	if ctrl != name+"-controller" || host != name+"-host" {
		t.Fatalf("unexpected derived names: %q, %q", ctrl, host)
	}
}

func TestSecretFilesExpandWriteAndRead(t *testing.T) {
	t.Parallel()

	homeDir := t.TempDir()
	displayPath := SecretDisplayPath("gh-token")
	if displayPath != "~/.config/hosted-orca/secrets/gh-token" {
		t.Fatalf("unexpected display path %q", displayPath)
	}

	expanded, err := ExpandPath(displayPath, homeDir)
	if err != nil {
		t.Fatalf("ExpandPath: %v", err)
	}
	wantPath := filepath.Join(homeDir, ".config", "hosted-orca", "secrets", "gh-token")
	if expanded != wantPath {
		t.Fatalf("ExpandPath = %q, want %q", expanded, wantPath)
	}

	if err := WriteSecretFile(displayPath, "  github_pat_secret  ", homeDir); err != nil {
		t.Fatalf("WriteSecretFile: %v", err)
	}
	info, err := os.Stat(wantPath)
	if err != nil {
		t.Fatalf("Stat secret file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("secret file mode = %o, want 0600", perm)
	}

	got, err := ReadSecretFile(displayPath, homeDir)
	if err != nil {
		t.Fatalf("ReadSecretFile: %v", err)
	}
	if got != "github_pat_secret" {
		t.Fatalf("ReadSecretFile = %q, want %q", got, "github_pat_secret")
	}

	if _, err := ReadSecretFile("~/.config/hosted-orca/secrets/missing", homeDir); err == nil {
		t.Fatal("expected error reading missing secret file")
	}

	emptyPath := filepath.Join(homeDir, "empty-secret")
	if err := os.WriteFile(emptyPath, []byte("  \n"), 0o600); err != nil {
		t.Fatalf("write empty file: %v", err)
	}
	if _, err := ReadSecretFile(emptyPath, homeDir); err == nil {
		t.Fatal("expected error reading empty secret file")
	}
}

func TestFindByManifestPathAndResolveForManifest(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	manifestA := filepath.Join(tmp, "proj-a", "host.yaml")
	manifestB := filepath.Join(tmp, "proj-b", "host.yaml")
	for _, p := range []string{manifestA, manifestB} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(p, []byte("version: \"1\"\n"), 0o644); err != nil {
			t.Fatalf("write manifest: %v", err)
		}
	}

	cfg := Config{}
	cfg.Put(Installation{Name: "proj-a", HostApp: "proj-a-host", ManifestPath: manifestA})
	cfg.Put(Installation{Name: "proj-b", HostApp: "proj-b-host", ManifestPath: manifestB})
	// Current is now proj-b.

	if got, ok := cfg.FindByManifestPath(manifestA); !ok || got.Name != "proj-a" {
		t.Fatalf("FindByManifestPath(manifestA) = (%+v, %v), want proj-a", got, ok)
	}
	if _, ok := cfg.FindByManifestPath(filepath.Join(tmp, "other", "host.yaml")); ok {
		t.Fatal("expected false for unbound manifest path")
	}

	// Matching manifest beats Current (proj-b).
	resolved, err := cfg.ResolveForManifest("", manifestA)
	if err != nil || resolved.Name != "proj-a" {
		t.Fatalf("ResolveForManifest(manifestA) = (%+v, %v), want proj-a", resolved, err)
	}

	// Explicit --name beats matching manifest.
	resolved, err = cfg.ResolveForManifest("proj-b", manifestA)
	if err != nil || resolved.Name != "proj-b" {
		t.Fatalf("ResolveForManifest(proj-b, manifestA) = (%+v, %v), want proj-b", resolved, err)
	}

	// Unbound manifest or empty manifest falls back to Current (proj-b).
	resolved, err = cfg.ResolveForManifest("", "")
	if err != nil || resolved.Name != "proj-b" {
		t.Fatalf("ResolveForManifest fallback = (%+v, %v), want proj-b", resolved, err)
	}
}

func TestEffectiveProviderDefaultAndAWSFieldsRoundTrip(t *testing.T) {
	t.Parallel()

	legacy := Installation{Name: "legacy-fly"}
	if got := legacy.EffectiveProvider(); got != "fly" {
		t.Fatalf("EffectiveProvider on empty Provider = %q, want fly", got)
	}

	path := filepath.Join(t.TempDir(), "config.json")
	cfg := Config{}
	cfg.Put(Installation{
		Name:                "orca-aws",
		Provider:            "AWS",
		ControllerApp:       "orca-aws-controller",
		ControllerURL:       "https://example.lambda-url.ap-south-1.on.aws",
		HostApp:             "orca-aws-host",
		Region:              "ap-south-1",
		HostVolumeSizeGB:    20,
		HostID:              "i-12345",
		HostVolumeID:        "vol-12345",
		AWSAccountID:        "123456789012",
		AWSProfile:          "hosted-orca",
		AWSLambdaFunction:   "orca-aws-controller",
		AWSDynamoTable:      "orca-aws-controller-state",
		AWSLaunchTemplateID: "lt-12345",
		AWSSecurityGroupID:  "sg-12345",
		AWSInstanceType:     "t3.medium",
		AWSControllerRole:   "orca-aws-controller-role",
		AWSHostRole:         "orca-aws-host-role",
		AWSHostProfile:      "orca-aws-host-profile",
	})
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	reloaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	inst, err := reloaded.Resolve("orca-aws")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if inst.EffectiveProvider() != "aws" {
		t.Fatalf("EffectiveProvider = %q, want aws", inst.EffectiveProvider())
	}
	if inst.HostID != "i-12345" || inst.HostVolumeID != "vol-12345" || inst.AWSLaunchTemplateID != "lt-12345" || inst.AWSHostProfile != "orca-aws-host-profile" || inst.AWSProfile != "hosted-orca" {
		t.Fatalf("unexpected AWS installation round-trip: %+v", inst)
	}
}
