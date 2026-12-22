package awsinstaller

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// WriteAWSProfileOptions configures saving credentials and region into AWS shared files.
type WriteAWSProfileOptions struct {
	HomeDir         string
	Getenv          func(string) string
	Profile         string
	Region          string
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}

// WriteAWSProfileResult describes the written profile and file paths.
type WriteAWSProfileResult struct {
	Profile         string
	CredentialsPath string
	ConfigPath      string
}

// AWSCredentialsPaths resolves the AWS shared credentials and config file paths.
func AWSCredentialsPaths(homeDir string, getenv func(string) string) (credentialsPath, configPath string, err error) {
	resolvedHome := strings.TrimSpace(homeDir)
	if resolvedHome == "" {
		resolvedHome, err = os.UserHomeDir()
		if err != nil {
			return "", "", fmt.Errorf("resolve home directory: %w", err)
		}
	}

	if getenv != nil {
		if envCreds := strings.TrimSpace(getenv("AWS_SHARED_CREDENTIALS_FILE")); envCreds != "" {
			credentialsPath = expandHomePrefix(envCreds, resolvedHome)
		}
		if envConfig := strings.TrimSpace(getenv("AWS_CONFIG_FILE")); envConfig != "" {
			configPath = expandHomePrefix(envConfig, resolvedHome)
		}
	}

	if credentialsPath == "" {
		credentialsPath = filepath.Join(resolvedHome, ".aws", "credentials")
	}
	if configPath == "" {
		configPath = filepath.Join(resolvedHome, ".aws", "config")
	}
	return credentialsPath, configPath, nil
}

func expandHomePrefix(path, homeDir string) string {
	if path == "~" {
		return homeDir
	}
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, "~\\") {
		return filepath.Join(homeDir, path[2:])
	}
	return path
}

// ListLocalAWSProfiles returns all unique profile names found in credentialsPath and configPath.
func ListLocalAWSProfiles(credentialsPath, configPath string) ([]string, error) {
	seen := map[string]bool{}
	if err := collectINIProfiles(credentialsPath, false, seen); err != nil {
		return nil, err
	}
	if err := collectINIProfiles(configPath, true, seen); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}

// HasLocalAWSProfile reports whether profile exists in credentialsPath or configPath.
func HasLocalAWSProfile(credentialsPath, configPath, profile string) bool {
	target := strings.TrimSpace(profile)
	if target == "" {
		return false
	}
	profiles, err := ListLocalAWSProfiles(credentialsPath, configPath)
	if err != nil {
		return false
	}
	for _, p := range profiles {
		if p == target {
			return true
		}
	}
	return false
}

// ResolveDefaultAWSProfile chooses the target AWS profile when no explicit CLI flag is set.
// Priority: explicitFlag -> savedProfile -> "hosted-orca" (if present locally and env does not override) -> "".
func ResolveDefaultAWSProfile(explicitFlag, savedProfile, homeDir string, getenv func(string) string) string {
	if p := strings.TrimSpace(explicitFlag); p != "" {
		return p
	}
	if p := strings.TrimSpace(savedProfile); p != "" {
		return p
	}
	if getenv != nil {
		if strings.TrimSpace(getenv("AWS_PROFILE")) != "" ||
			strings.TrimSpace(getenv("AWS_DEFAULT_PROFILE")) != "" ||
			(strings.TrimSpace(getenv("AWS_ACCESS_KEY_ID")) != "" && strings.TrimSpace(getenv("AWS_SECRET_ACCESS_KEY")) != "") {
			return ""
		}
	}
	credsPath, cfgPath, err := AWSCredentialsPaths(homeDir, getenv)
	if err != nil {
		return ""
	}
	if HasLocalAWSProfile(credsPath, cfgPath, DefaultProfileName) {
		return DefaultProfileName
	}
	return ""
}

func collectINIProfiles(path string, isConfig bool, out map[string]bool) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read %s: %w", path, err)
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "[") || !strings.HasSuffix(trimmed, "]") {
			continue
		}
		header := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
		if isConfig && strings.HasPrefix(header, "profile ") {
			header = strings.TrimSpace(strings.TrimPrefix(header, "profile "))
		}
		if header != "" {
			out[header] = true
		}
	}
	return nil
}

// WriteAWSProfile upserts one profile section in ~/.aws/credentials and ~/.aws/config without touching other profiles.
func WriteAWSProfile(opts WriteAWSProfileOptions) (WriteAWSProfileResult, error) {
	profile := strings.TrimSpace(opts.Profile)
	if profile == "" {
		profile = DefaultProfileName
	}
	if err := validateSingleLineField("AWS profile name", profile, true); err != nil {
		return WriteAWSProfileResult{}, err
	}

	accessKey := strings.TrimSpace(opts.AccessKeyID)
	secretKey := strings.TrimSpace(opts.SecretAccessKey)
	sessionToken := strings.TrimSpace(opts.SessionToken)
	if accessKey == "" || secretKey == "" {
		return WriteAWSProfileResult{}, fmt.Errorf("AWS access key ID and secret access key are required")
	}
	if err := validateSingleLineField("AWS access key ID", accessKey, false); err != nil {
		return WriteAWSProfileResult{}, err
	}
	if err := validateSingleLineField("AWS secret access key", secretKey, false); err != nil {
		return WriteAWSProfileResult{}, err
	}
	if sessionToken != "" {
		if err := validateSingleLineField("AWS session token", sessionToken, false); err != nil {
			return WriteAWSProfileResult{}, err
		}
	}

	region := strings.TrimSpace(opts.Region)
	if region == "" {
		region = DefaultRegion
	}
	if err := validateSingleLineField("AWS region", region, false); err != nil {
		return WriteAWSProfileResult{}, err
	}

	credsPath, configPath, err := AWSCredentialsPaths(opts.HomeDir, opts.Getenv)
	if err != nil {
		return WriteAWSProfileResult{}, err
	}

	credUpdates := []iniKV{
		{key: "aws_access_key_id", value: accessKey},
		{key: "aws_secret_access_key", value: secretKey},
	}
	var credRemovals []string
	if sessionToken != "" {
		credUpdates = append(credUpdates, iniKV{key: "aws_session_token", value: sessionToken})
	} else {
		credRemovals = append(credRemovals, "aws_session_token")
	}
	if err := upsertINIFile(credsPath, profile, credUpdates, credRemovals); err != nil {
		return WriteAWSProfileResult{}, fmt.Errorf("write AWS credentials file: %w", err)
	}

	configSection := "profile " + profile
	if profile == "default" {
		configSection = "default"
	}
	cfgUpdates := []iniKV{
		{key: "region", value: region},
		{key: "output", value: "json"},
	}
	if err := upsertINIFile(configPath, configSection, cfgUpdates, nil); err != nil {
		return WriteAWSProfileResult{}, fmt.Errorf("write AWS config file: %w", err)
	}

	return WriteAWSProfileResult{
		Profile:         profile,
		CredentialsPath: credsPath,
		ConfigPath:      configPath,
	}, nil
}

func validateSingleLineField(label, val string, disallowBrackets bool) error {
	if strings.ContainsAny(val, "\r\n") {
		return fmt.Errorf("%s cannot contain newline characters", label)
	}
	if disallowBrackets && strings.ContainsAny(val, "[]") {
		return fmt.Errorf("%s cannot contain [ or ]", label)
	}
	return nil
}

type iniKV struct {
	key   string
	value string
}

func upsertINIFile(path, section string, updates []iniKV, removeKeys []string) error {
	existingBytes, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}

	updatedContent := upsertINISection(string(existingBytes), section, updates, removeKeys)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create directory %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-aws-*")
	if err != nil {
		return fmt.Errorf("create temp file in %s: %w", dir, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.WriteString(updatedContent); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func upsertINISection(content, section string, updates []iniKV, removeKeys []string) string {
	updateMap := make(map[string]string, len(updates))
	order := make([]string, 0, len(updates))
	for _, kv := range updates {
		updateMap[kv.key] = kv.value
		order = append(order, kv.key)
	}
	removeSet := make(map[string]bool, len(removeKeys))
	for _, k := range removeKeys {
		removeSet[k] = true
	}

	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	var lines []string
	if normalized != "" {
		lines = strings.Split(normalized, "\n")
		if len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
	}

	targetHeader := "[" + section + "]"
	seenKeys := map[string]bool{}
	var out []string
	inTarget := false
	foundTarget := false

	appendMissingKeys := func() {
		for _, k := range order {
			if !seenKeys[k] {
				out = append(out, fmt.Sprintf("%s = %s", k, updateMap[k]))
			}
		}
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			if inTarget {
				appendMissingKeys()
			}
			inTarget = trimmed == targetHeader
			if inTarget {
				foundTarget = true
			}
			out = append(out, line)
			continue
		}

		if !inTarget {
			out = append(out, line)
			continue
		}

		if idx := strings.IndexByte(line, '='); idx >= 0 && !strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(trimmed, ";") {
			key := strings.TrimSpace(line[:idx])
			if removeSet[key] {
				continue
			}
			if val, ok := updateMap[key]; ok {
				seenKeys[key] = true
				out = append(out, fmt.Sprintf("%s = %s", key, val))
				continue
			}
		}
		out = append(out, line)
	}

	if inTarget {
		appendMissingKeys()
	} else if !foundTarget {
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		out = append(out, targetHeader)
		for _, k := range order {
			out = append(out, fmt.Sprintf("%s = %s", k, updateMap[k]))
		}
	}

	return strings.Join(out, "\n") + "\n"
}
