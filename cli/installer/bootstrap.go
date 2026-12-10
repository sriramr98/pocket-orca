package installer

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/hosted-orca/cli/manifest"
	"github.com/hosted-orca/cli/pairing"
)

func bootstrapOrcaHost(ctx context.Context, deps Dependencies, out io.Writer, hostApp, hostMachineID string, hostSecrets map[string]string, hostRebuilt bool) (string, error) {
	if err := ensureOrcaRelayAuth(ctx, deps, out, hostApp); err != nil {
		return "", err
	}
	secretsConfigured, err := persistHostSecrets(ctx, deps, out, hostApp, hostSecrets)
	if err != nil {
		return "", err
	}
	needsRestart := secretsConfigured && !hostRebuilt
	if needsRestart {
		if err := deps.Fly.RestartMachine(ctx, hostApp, hostMachineID); err != nil {
			return "", err
		}
		fmt.Fprintln(out, "Restarted Orca Host so running orca-ide inherits updated secrets.")
		fmt.Fprintln(out, "Waiting for Orca Host to restart...")
	}
	return createOrcaPairingOffer(ctx, deps, out, hostApp, needsRestart)
}

func ensureOrcaRelayAuth(ctx context.Context, deps Dependencies, out io.Writer, hostApp string) error {
	_, _, statusErr := runHostSSH(ctx, deps.Runner, hostApp, "orca-ide auth status --json", nil, false, nil)
	if statusErr == nil {
		fmt.Fprintln(out, "Orca Relay is already signed in on the Orca Host.")
		return nil
	}

	fmt.Fprintln(out, "Sign in to Orca Relay on the Orca Host.")
	fmt.Fprintln(out, "Open the verification URL in a browser, confirm the code, and approve.")
	_, stderr, err := runHostSSH(ctx, deps.Runner, hostApp, "orca-ide auth login", deps.In, true, out)
	if err != nil {
		return fmt.Errorf("run orca-ide auth login: %w (%s)", err, strings.TrimSpace(stderr))
	}
	return nil
}

func promptGitHubPAT(in io.Reader, out io.Writer, patFlag string) (string, error) {
	pat := strings.TrimSpace(patFlag)
	if pat != "" || in == nil {
		return pat, nil
	}
	fmt.Fprintln(out, "Create a fine-grained GitHub PAT for selected repositories with Contents (read/write) and Pull requests (read/write):")
	fmt.Fprintln(out, "https://github.com/settings/personal-access-tokens/new?name=hosted-orca-host&contents=write&pull_requests=write")
	fmt.Fprint(out, "Enter fine-grained GitHub PAT (leave empty to skip): ")
	reader := bufio.NewReader(in)
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read GitHub PAT: %w", err)
	}
	return strings.TrimSpace(line), nil
}

func persistHostSecrets(ctx context.Context, deps Dependencies, out io.Writer, hostApp string, secrets map[string]string) (bool, error) {
	if len(secrets) == 0 {
		fmt.Fprintln(out, "Skipped GitHub PAT setup.")
		return false, nil
	}

	keys := make([]string, 0, len(secrets))
	for k, v := range secrets {
		if strings.TrimSpace(v) != "" {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		fmt.Fprintln(out, "Skipped GitHub PAT setup.")
		return false, nil
	}
	sort.Strings(keys)

	var envBuf strings.Builder
	for _, k := range keys {
		envBuf.WriteString(fmt.Sprintf("export %s=%s\n", k, posixSingleQuote(secrets[k])))
	}

	steps := []string{
		"mkdir -p /data/home/.config/orca-host",
		"umask 077",
		"cat > /data/home/.config/orca-host/env",
		"chmod 600 /data/home/.config/orca-host/env",
		`for rc in /data/home/.profile /data/home/.bashrc; do grep -qsF '/data/home/.config/orca-host/env' "$rc" || printf '\n[ -f /data/home/.config/orca-host/env ] && . /data/home/.config/orca-host/env\n' >> "$rc"; done`,
		". /data/home/.config/orca-host/env",
	}
	hasGHToken := strings.TrimSpace(secrets["GH_TOKEN"]) != ""
	if hasGHToken {
		steps = append(steps, "gh auth setup-git")
	}
	remoteScript := strings.Join(steps, " && ")

	_, stderr, err := runHostSSH(ctx, deps.Runner, hostApp, remoteScript, strings.NewReader(envBuf.String()), false, nil)
	if err != nil {
		return false, fmt.Errorf("persist secrets in Host State: %w (%s)", err, strings.TrimSpace(stderr))
	}
	if hasGHToken {
		fmt.Fprintln(out, "Saved secrets in Host State and ran gh auth setup-git.")
	} else {
		fmt.Fprintln(out, "Saved secrets in Host State.")
	}
	return true, nil
}

func createOrcaPairingOffer(ctx context.Context, deps Dependencies, out io.Writer, hostApp string, waitAfterRestart bool) (string, error) {
	maxAttempts := 1
	if waitAfterRestart {
		maxAttempts = 15
	}
	interval := deps.RetryInterval
	if interval <= 0 {
		interval = 2 * time.Second
	}

	var stdout, stderr string
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		stdout, stderr, err = runHostSSH(ctx, deps.Runner, hostApp, "orca-ide pair --mobile --relay --json", nil, false, nil)
		if err == nil {
			break
		}
		if attempt == maxAttempts {
			return "", fmt.Errorf("create initial Orca Pairing offer: %w (%s)", err, strings.TrimSpace(stderr))
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("create initial Orca Pairing offer: %w", ctx.Err())
		case <-time.After(interval):
		}
	}

	pairingURL := extractOrcaPairingURL(stdout)
	fmt.Fprintln(out, "")
	fmt.Fprintln(out, "=== Orca Pairing (Mobile via Relay) ===")
	if pairingURL != "" {
		if qr, qrErr := pairing.RenderTerminalQR(pairingURL); qrErr == nil {
			fmt.Fprintln(out, "Scan this QR code in Orca Mobile (expires in 10 minutes):")
			fmt.Fprint(out, qr)
		}
		fmt.Fprintf(out, "Orca Pairing URL: %s\n", pairingURL)
	} else {
		fmt.Fprintln(out, strings.TrimSpace(stdout))
	}
	fmt.Fprintln(out, "")
	return pairingURL, nil
}

func applyConfiguration(ctx context.Context, deps Dependencies, out io.Writer, hostApp string, m *manifest.Manifest) error {
	script := m.ConfigurationPlan().RenderScript()
	if script == "" {
		return nil
	}
	fmt.Fprintln(out, "Applying Configuration to Host State...")
	_, stderr, err := runHostSSH(ctx, deps.Runner, hostApp, script, nil, false, nil)
	if err != nil {
		return fmt.Errorf("apply Configuration to Host State: %w (%s)", err, strings.TrimSpace(stderr))
	}
	return nil
}

func runHostSSH(
	ctx context.Context,
	runner CommandRunner,
	hostApp string,
	remoteCmd string,
	stdin io.Reader,
	interactive bool,
	stdout io.Writer,
) (string, string, error) {
	shellCmd := "sh -lc " + posixSingleQuote(remoteCmd)
	return runner.Run(ctx, CommandSpec{
		Name:        "fly",
		Args:        []string{"ssh", "console", "-a", hostApp, "-C", shellCmd},
		Stdin:       stdin,
		Stdout:      stdout,
		Interactive: interactive,
	})
}

func extractOrcaPairingURL(rawJSON string) string {
	trimmed := strings.TrimSpace(rawJSON)
	if trimmed == "" {
		return ""
	}

	var parsed map[string]any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		start := strings.IndexByte(trimmed, '{')
		end := strings.LastIndexByte(trimmed, '}')
		if start >= 0 && end > start {
			_ = json.Unmarshal([]byte(trimmed[start:end+1]), &parsed)
		}
	}
	if parsed != nil {
		if found := findOrcaPairingURL(parsed); found != "" {
			return found
		}
	}

	for _, field := range strings.Fields(trimmed) {
		cleaned := strings.Trim(field, `"'(),[]{}<>`)
		if strings.HasPrefix(cleaned, "orca://") {
			return cleaned
		}
	}
	return ""
}

func findOrcaPairingURL(m map[string]any) string {
	for _, key := range []string{"pairingUrl", "pairing_url", "url", "deepLink", "link"} {
		if val, ok := m[key].(string); ok && strings.TrimSpace(val) != "" {
			return strings.TrimSpace(val)
		}
	}
	for _, nestedKey := range []string{"result", "data"} {
		if nested, ok := m[nestedKey].(map[string]any); ok {
			if found := findOrcaPairingURL(nested); found != "" {
				return found
			}
		}
	}
	return ""
}

func posixSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
