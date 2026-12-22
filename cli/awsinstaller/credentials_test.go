package awsinstaller

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteAWSProfilePreservesOtherSectionsAndPermissions(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	awsDir := filepath.Join(home, ".aws")
	if err := os.MkdirAll(awsDir, 0o700); err != nil {
		t.Fatalf("mkdir .aws: %v", err)
	}
	credsPath := filepath.Join(awsDir, "credentials")
	configPath := filepath.Join(awsDir, "config")

	origCreds := "# existing header\n[default]\naws_access_key_id = AKIAEXISTINGDEFAULT\naws_secret_access_key = existing-secret\n\n[work]\naws_access_key_id = AKIAWORK\naws_secret_access_key = work-secret\n"
	origConfig := "[default]\nregion = us-east-1\n\n[profile work]\nregion = eu-west-1\n"
	if err := os.WriteFile(credsPath, []byte(origCreds), 0o600); err != nil {
		t.Fatalf("seed credentials: %v", err)
	}
	if err := os.WriteFile(configPath, []byte(origConfig), 0o600); err != nil {
		t.Fatalf("seed config: %v", err)
	}

	res, err := WriteAWSProfile(WriteAWSProfileOptions{
		HomeDir:         home,
		Profile:         DefaultProfileName,
		Region:          "ap-south-1",
		AccessKeyID:     "AKIANEWDEPLOYERKEY12",
		SecretAccessKey: "new-deployer-secret",
	})
	if err != nil {
		t.Fatalf("WriteAWSProfile(create): %v", err)
	}
	if res.Profile != DefaultProfileName || res.CredentialsPath != credsPath || res.ConfigPath != configPath {
		t.Fatalf("unexpected WriteAWSProfile result: %+v", res)
	}

	credsBytes, err := os.ReadFile(credsPath)
	if err != nil {
		t.Fatalf("read creds: %v", err)
	}
	credsText := string(credsBytes)
	for _, want := range []string{
		"# existing header",
		"[default]",
		"AKIAEXISTINGDEFAULT",
		"[work]",
		"AKIAWORK",
		"[hosted-orca]",
		"aws_access_key_id = AKIANEWDEPLOYERKEY12",
		"aws_secret_access_key = new-deployer-secret",
	} {
		if !strings.Contains(credsText, want) {
			t.Errorf("credentials missing %q:\n%s", want, credsText)
		}
	}

	info, err := os.Stat(credsPath)
	if err != nil {
		t.Fatalf("stat creds: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("credentials permissions = %o, want 0600", perm)
	}

	configBytes, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	configText := string(configBytes)
	for _, want := range []string{
		"[default]\nregion = us-east-1",
		"[profile work]\nregion = eu-west-1",
		"[profile hosted-orca]",
		"region = ap-south-1",
		"output = json",
	} {
		if !strings.Contains(configText, want) {
			t.Errorf("config missing %q:\n%s", want, configText)
		}
	}

	// Update existing section with session token, then clear session token cleanly.
	if _, err := WriteAWSProfile(WriteAWSProfileOptions{
		HomeDir:         home,
		Profile:         DefaultProfileName,
		Region:          "us-west-2",
		AccessKeyID:     "AKIANEWDEPLOYERKEY99",
		SecretAccessKey: "rotated-secret",
		SessionToken:    "temp-session-token",
	}); err != nil {
		t.Fatalf("WriteAWSProfile(update with token): %v", err)
	}
	if _, err := WriteAWSProfile(WriteAWSProfileOptions{
		HomeDir:         home,
		Profile:         DefaultProfileName,
		Region:          "us-west-2",
		AccessKeyID:     "AKIANEWDEPLOYERKEY99",
		SecretAccessKey: "rotated-secret",
	}); err != nil {
		t.Fatalf("WriteAWSProfile(clear token): %v", err)
	}

	updatedCredsBytes, _ := os.ReadFile(credsPath)
	updatedCreds := string(updatedCredsBytes)
	if strings.Contains(updatedCreds, "temp-session-token") || strings.Contains(updatedCreds, "AKIANEWDEPLOYERKEY12") {
		t.Fatalf("expected stale key/session token to be removed:\n%s", updatedCreds)
	}
	if !strings.Contains(updatedCreds, "AKIAEXISTINGDEFAULT") || !strings.Contains(updatedCreds, "AKIAWORK") {
		t.Fatalf("expected other profiles preserved after update:\n%s", updatedCreds)
	}

	profiles, err := ListLocalAWSProfiles(credsPath, configPath)
	if err != nil {
		t.Fatalf("ListLocalAWSProfiles: %v", err)
	}
	if strings.Join(profiles, ",") != "default,hosted-orca,work" {
		t.Fatalf("ListLocalAWSProfiles = %v, want [default hosted-orca work]", profiles)
	}
}

func TestAWSCredentialsPathsEnvAndResolveDefaultProfile(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	env := map[string]string{
		"AWS_SHARED_CREDENTIALS_FILE": "~/custom/creds",
		"AWS_CONFIG_FILE":             filepath.Join(home, "custom", "cfg"),
	}
	getenv := func(k string) string { return env[k] }

	credsPath, cfgPath, err := AWSCredentialsPaths(home, getenv)
	if err != nil {
		t.Fatalf("AWSCredentialsPaths: %v", err)
	}
	if credsPath != filepath.Join(home, "custom", "creds") {
		t.Fatalf("credsPath = %q", credsPath)
	}
	if cfgPath != filepath.Join(home, "custom", "cfg") {
		t.Fatalf("cfgPath = %q", cfgPath)
	}

	// No hosted-orca profile yet -> empty.
	if got := ResolveDefaultAWSProfile("", "", home, getenv); got != "" {
		t.Fatalf("expected empty profile before setup, got %q", got)
	}

	if _, err := WriteAWSProfile(WriteAWSProfileOptions{
		HomeDir:         home,
		Getenv:          getenv,
		Profile:         DefaultProfileName,
		Region:          "ap-south-1",
		AccessKeyID:     "AKIAPROFILETEST12345",
		SecretAccessKey: "secret",
	}); err != nil {
		t.Fatalf("WriteAWSProfile: %v", err)
	}

	if got := ResolveDefaultAWSProfile("", "", home, getenv); got != DefaultProfileName {
		t.Fatalf("ResolveDefaultAWSProfile = %q, want %q", got, DefaultProfileName)
	}
	if got := ResolveDefaultAWSProfile("custom", DefaultProfileName, home, getenv); got != "custom" {
		t.Fatalf("explicit flag should win, got %q", got)
	}
	env["AWS_PROFILE"] = "ci-role"
	if got := ResolveDefaultAWSProfile("", "", home, getenv); got != "" {
		t.Fatalf("env AWS_PROFILE should defer to default chain, got %q", got)
	}
}
