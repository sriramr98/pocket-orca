package installer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/hosted-orca/cli/pairing"
)

type controllerSecrets struct {
	ControllerApp     string
	HostApp           string
	Region            string
	FlyAPIToken       string
	HostID            string
	VolumeID          string
	VolumeSizeGB      int
	PairingSecretHash string
	HelperToken       string
	HostImage         string
}

func setHostSecrets(ctx context.Context, runner CommandRunner, hostApp string, secrets map[string]string, stage bool) error {
	if len(secrets) == 0 {
		return nil
	}
	keys := make([]string, 0, len(secrets))
	for k := range secrets {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var lines []string
	for _, k := range keys {
		lines = append(lines, k+"="+secrets[k])
	}
	payload := strings.Join(lines, "\n") + "\n"

	args := []string{"secrets", "import"}
	if stage {
		args = append(args, "--stage")
	}
	args = append(args, "-a", hostApp)

	_, stderr, err := runner.Run(ctx, CommandSpec{
		Name:  "fly",
		Args:  args,
		Stdin: strings.NewReader(payload),
	})
	if err != nil {
		return fmt.Errorf("set Orca Host secrets: %w (%s)", err, strings.TrimSpace(stderr))
	}
	return nil
}

func cloneStringMap(src map[string]string) map[string]string {
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func createHostDeployToken(ctx context.Context, runner CommandRunner, hostApp string) (string, error) {
	stdout, stderr, err := runner.Run(ctx, CommandSpec{
		Name: "fly",
		Args: []string{
			"tokens", "create", "deploy",
			"-a", hostApp,
			"--expiry", deployTokenExpiry,
			"--name", deployTokenName,
		},
	})
	if err != nil {
		return "", fmt.Errorf("create app deploy token for %q: %w (%s)", hostApp, err, strings.TrimSpace(stderr))
	}
	token := strings.TrimSpace(stdout)
	if token == "" {
		return "", fmt.Errorf("create app deploy token for %q: empty token", hostApp)
	}
	return token, nil
}

func importControllerSecrets(ctx context.Context, runner CommandRunner, s controllerSecrets) error {
	lines := []string{
		"FLY_API_TOKEN=" + s.FlyAPIToken,
		"FLY_HOST_APP=" + s.HostApp,
		"FLY_REGION=" + s.Region,
		"ORCA_HOST_ID=" + s.HostID,
		"ORCA_VOLUME_ID=" + s.VolumeID,
		"CONTROLLER_PAIRING_SECRET_HASH=" + s.PairingSecretHash,
	}
	if s.VolumeSizeGB > 0 {
		lines = append(lines, fmt.Sprintf("ORCA_VOLUME_SIZE_GB=%d", s.VolumeSizeGB))
	}
	if s.HelperToken != "" {
		lines = append(lines, "ORCA_HOST_HELPER_TOKEN="+s.HelperToken)
	}
	if s.HostImage != "" {
		lines = append(lines, "ORCA_HOST_IMAGE="+s.HostImage)
	}
	payload := strings.Join(lines, "\n") + "\n"

	_, stderr, err := runner.Run(ctx, CommandSpec{
		Name:  "fly",
		Args:  []string{"secrets", "import", "--stage", "-a", s.ControllerApp},
		Stdin: strings.NewReader(payload),
	})
	if err != nil {
		return fmt.Errorf("set Lifecycle Controller secrets: %w (%s)", err, strings.TrimSpace(stderr))
	}
	return nil
}

// RotateControllerPairing generates a fresh Controller Pairing code on controllerApp without redeploying and prints it.
func RotateControllerPairing(ctx context.Context, runner CommandRunner, out io.Writer, controllerApp, controllerURL string) error {
	if runner == nil {
		return errors.New("command runner is required")
	}
	secret, secretHash, err := pairing.NewSecret()
	if err != nil {
		return err
	}
	_, stderr, err := runner.Run(ctx, CommandSpec{
		Name: "fly",
		Args: []string{"secrets", "set", "--app", controllerApp, "CONTROLLER_PAIRING_SECRET_HASH=" + secretHash},
	})
	if err != nil {
		return fmt.Errorf("update Controller Pairing secret: %w (%s)", err, strings.TrimSpace(stderr))
	}
	if strings.TrimSpace(controllerURL) == "" {
		controllerURL = fmt.Sprintf("https://%s.fly.dev", controllerApp)
	}
	payload, err := pairing.FormatPayload(controllerURL, secret)
	if err != nil {
		return err
	}
	return printControllerPairing(out, controllerURL, secret, payload)
}

func printControllerPairing(out io.Writer, controllerURL, code, payload string) error {
	qr, err := pairing.RenderTerminalQR(payload)
	if err != nil {
		return err
	}
	deepLink, err := pairing.FormatDeepLink(controllerURL, code)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "")
	fmt.Fprintln(out, "=== Controller Pairing ===")
	fmt.Fprintln(out, "Scan this QR code in the Lifecycle App, or open the pairing link on your phone:")
	fmt.Fprint(out, qr)
	fmt.Fprintf(out, "Pairing Link: %s\n", deepLink)
	fmt.Fprintf(out, "Manual URL:   %s\n", controllerURL)
	fmt.Fprintf(out, "Manual Code:  %s\n", code)
	fmt.Fprintf(out, "QR Payload:   %s\n", payload)
	fmt.Fprintln(out, "")
	return nil
}
