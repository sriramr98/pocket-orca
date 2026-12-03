// Package installer provisions and configures a Hosted Orca Installation on Fly.io.
package installer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/hosted-orca/setup/config"
	"github.com/hosted-orca/setup/flyapi"
	"github.com/hosted-orca/setup/manifest"
	"github.com/hosted-orca/setup/pairing"
)

const (
	controllerVolumeName   = "controller_data"
	controllerVolumeSizeGB = 1
	hostVolumeName         = "orca_data"
	hostVolumeSizeGB       = 40
	defaultOrgSlug         = "personal"
	deployTokenExpiry      = "175200h0m0s"
	deployTokenName        = "hosted-orca-controller"

	// hostStateConfigDir is the directory inside Host State (the mounted /data
	// volume) where the setup tool persists Orca Host metadata.
	hostStateConfigDir = "/data/home/.config/orca-host"
	// toolchainFingerprintPath is the Host State file recording the fingerprint
	// of the Toolchain last baked into the Orca Host image, used to decide
	// whether a re-run must rebuild.
	toolchainFingerprintPath = hostStateConfigDir + "/toolchain-fingerprint"
)

var validAppNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*[a-z0-9]$|^[a-z0-9]$`)

// FlyClient accesses Fly.io Machines API endpoints required for Installation setup.
type FlyClient interface {
	ResolveRegion(ctx context.Context, preferred string) (flyapi.RegionResolution, error)
	EnsureApp(ctx context.Context, req flyapi.EnsureAppRequest) (flyapi.App, error)
	EnsureVolume(ctx context.Context, appName string, req flyapi.CreateVolumeRequest) (flyapi.Volume, error)
	ListMachines(ctx context.Context, appName string) ([]flyapi.Machine, error)
	StartMachine(ctx context.Context, appName, machineID string) error
	RestartMachine(ctx context.Context, appName, machineID string) error
}

// CommandSpec describes a local CLI command to execute.
type CommandSpec struct {
	Name        string
	Args        []string
	Dir         string
	Stdin       io.Reader
	Stdout      io.Writer
	Stderr      io.Writer
	Interactive bool
}

// CommandRunner executes external CLI commands such as fly and fly ssh console.
type CommandRunner interface {
	Run(ctx context.Context, spec CommandSpec) (stdout string, stderr string, err error)
}

// ExecRunner executes commands on the local operating system.
type ExecRunner struct{}

// Run executes spec using os/exec.
func (ExecRunner) Run(ctx context.Context, spec CommandSpec) (string, string, error) {
	cmd := exec.CommandContext(ctx, spec.Name, spec.Args...)
	if spec.Dir != "" {
		cmd.Dir = spec.Dir
	}
	cmd.Stdin = spec.Stdin

	var outBuf, errBuf bytes.Buffer
	if spec.Interactive {
		if spec.Stdout != nil {
			cmd.Stdout = io.MultiWriter(spec.Stdout, &outBuf)
		} else {
			cmd.Stdout = os.Stdout
		}
		if spec.Stderr != nil {
			cmd.Stderr = io.MultiWriter(spec.Stderr, &errBuf)
		} else {
			cmd.Stderr = os.Stderr
		}
	} else {
		cmd.Stdout = &outBuf
		cmd.Stderr = &errBuf
	}

	err := cmd.Run()
	return outBuf.String(), errBuf.String(), err
}

// Options configures Installation provisioning.
type Options struct {
	ControllerApp     string
	HostApp           string
	OrgSlug           string
	Region            string
	HostVolumeSizeGB  int
	RepoRoot          string
	GitHubPAT         string
	SkipHostBootstrap bool
	Manifest          *manifest.Manifest
}

// SetupPlan describes the resolved Fly Apps and Fly Volumes for an Installation.
type SetupPlan struct {
	ControllerApp          string
	HostApp                string
	OrgSlug                string
	Region                 string
	HostNetwork            string
	ControllerDir          string
	HostDir                string
	ControllerVolumeName   string
	ControllerVolumeSizeGB int
	HostVolumeName         string
	HostVolumeSizeGB       int
}

// Dependencies holds the external clients and streams used by Run.
type Dependencies struct {
	Fly    FlyClient
	Runner CommandRunner
	In     io.Reader
	Out    io.Writer
}

// SetupResult holds the provisioned resource IDs and pairing details.
type SetupResult struct {
	ControllerApp      string
	ControllerURL      string
	HostApp            string
	Region             string
	RegionFallbackFrom string
	ControllerVolumeID string
	HostID             string
	HostVolumeID       string
	HostImage          string
	PairingCode        string
	PairingPayload     string
	OrcaPairingURL     string
}

// BuildPlan validates options and constructs a deterministic Installation plan.
func BuildPlan(opts Options) (SetupPlan, error) {
	ctrlApp := strings.TrimSpace(opts.ControllerApp)
	hostApp := strings.TrimSpace(opts.HostApp)
	if !isValidFlyAppName(ctrlApp) {
		return SetupPlan{}, fmt.Errorf("invalid Lifecycle Controller Fly App name %q", opts.ControllerApp)
	}
	if !isValidFlyAppName(hostApp) {
		return SetupPlan{}, fmt.Errorf("invalid Orca Host Fly App name %q", opts.HostApp)
	}
	if ctrlApp == hostApp {
		return SetupPlan{}, errors.New("Lifecycle Controller and Orca Host must use separate Fly Apps")
	}

	orgSlug := strings.TrimSpace(opts.OrgSlug)
	if orgSlug == "" {
		orgSlug = defaultOrgSlug
	}
	region, err := config.ValidateRegion(opts.Region)
	if err != nil {
		return SetupPlan{}, err
	}
	repoRoot := strings.TrimSpace(opts.RepoRoot)
	if repoRoot == "" {
		repoRoot = "."
	}
	hostVolSizeGB := hostVolumeSizeGB
	if opts.HostVolumeSizeGB < 0 {
		return SetupPlan{}, fmt.Errorf("invalid Orca Host Fly Volume size %d GB: must be positive", opts.HostVolumeSizeGB)
	}
	if opts.HostVolumeSizeGB > 0 {
		hostVolSizeGB = opts.HostVolumeSizeGB
	}

	return SetupPlan{
		ControllerApp:          ctrlApp,
		HostApp:                hostApp,
		OrgSlug:                orgSlug,
		Region:                 region,
		HostNetwork:            "orca-host-" + hostApp,
		ControllerDir:          filepath.Join(repoRoot, "controller"),
		HostDir:                filepath.Join(repoRoot, "host"),
		ControllerVolumeName:   controllerVolumeName,
		ControllerVolumeSizeGB: controllerVolumeSizeGB,
		HostVolumeName:         hostVolumeName,
		HostVolumeSizeGB:       hostVolSizeGB,
	}, nil
}

func isValidFlyAppName(name string) bool {
	return name != "" && validAppNamePattern.MatchString(name)
}

// Run provisions both Fly Apps, sets secrets, deploys containers, prints Controller Pairing,
// and guides Orca Host authentication and initial Orca Pairing.
func Run(ctx context.Context, deps Dependencies, opts Options) (SetupResult, error) {
	if deps.Fly == nil {
		return SetupResult{}, errors.New("Fly client is required")
	}
	if deps.Runner == nil {
		return SetupResult{}, errors.New("command runner is required")
	}
	out := deps.Out
	if out == nil {
		out = io.Discard
	}

	plan, err := BuildPlan(opts)
	if err != nil {
		return SetupResult{}, err
	}

	regionRes, err := deps.Fly.ResolveRegion(ctx, plan.Region)
	if err != nil {
		return SetupResult{}, err
	}
	if regionRes.FallbackFrom != "" {
		fmt.Fprintf(out, "Region %s is unavailable. Use region %s.\n", regionRes.FallbackFrom, regionRes.Region)
	}
	plan.Region = regionRes.Region

	ctrlApp, err := deps.Fly.EnsureApp(ctx, flyapi.EnsureAppRequest{
		Name:    plan.ControllerApp,
		OrgSlug: plan.OrgSlug,
		Network: plan.HostNetwork,
	})
	if err != nil {
		return SetupResult{}, err
	}
	if _, err := deps.Fly.EnsureApp(ctx, flyapi.EnsureAppRequest{
		Name:    plan.HostApp,
		OrgSlug: plan.OrgSlug,
		Network: plan.HostNetwork,
	}); err != nil {
		return SetupResult{}, err
	}

	ctrlVol, err := deps.Fly.EnsureVolume(ctx, plan.ControllerApp, flyapi.CreateVolumeRequest{
		Name:   plan.ControllerVolumeName,
		Region: plan.Region,
		SizeGB: plan.ControllerVolumeSizeGB,
		Compute: &flyapi.ComputeHints{
			CPUKind:  "shared",
			CPUs:     1,
			MemoryMB: 256,
		},
	})
	if err != nil {
		return SetupResult{}, err
	}

	hostVol, err := deps.Fly.EnsureVolume(ctx, plan.HostApp, flyapi.CreateVolumeRequest{
		Name:   plan.HostVolumeName,
		Region: plan.Region,
		SizeGB: plan.HostVolumeSizeGB,
		Compute: &flyapi.ComputeHints{
			CPUKind:  "shared",
			CPUs:     2,
			MemoryMB: 4096,
		},
	})
	if err != nil {
		return SetupResult{}, err
	}

	toolchainFP := manifestToolchainFingerprint(opts.Manifest)

	hostMachine, rebuilt, err := provisionHostImage(ctx, deps, out, plan, hostVol.ID, toolchainFP, opts.Manifest)
	if err != nil {
		return SetupResult{}, err
	}

	if !strings.EqualFold(hostMachine.State, "started") {
		if err := deps.Fly.StartMachine(ctx, plan.HostApp, hostMachine.ID); err != nil {
			return SetupResult{}, err
		}
	}

	if rebuilt && toolchainFP != "" {
		if err := writePersistedToolchainFingerprint(ctx, deps, plan.HostApp, toolchainFP); err != nil {
			return SetupResult{}, err
		}
	}

	hostDeployToken, err := createHostDeployToken(ctx, deps.Runner, plan.HostApp)
	if err != nil {
		return SetupResult{}, err
	}

	pairingSecret, pairingSecretHash, err := pairing.NewSecret()
	if err != nil {
		return SetupResult{}, err
	}
	helperToken, _, err := pairing.NewSecret()
	if err != nil {
		return SetupResult{}, err
	}
	if err := setHostHelperSecret(ctx, deps.Runner, plan.HostApp, helperToken); err != nil {
		return SetupResult{}, err
	}

	if err := importControllerSecrets(ctx, deps.Runner, controllerSecrets{
		ControllerApp:     plan.ControllerApp,
		HostApp:           plan.HostApp,
		Region:            plan.Region,
		FlyAPIToken:       hostDeployToken,
		HostID:            hostMachine.ID,
		VolumeID:          hostVol.ID,
		VolumeSizeGB:      plan.HostVolumeSizeGB,
		PairingSecretHash: pairingSecretHash,
		HelperToken:       helperToken,
		HostImage:         hostMachine.Image,
	}); err != nil {
		return SetupResult{}, err
	}

	fmt.Fprintf(out, "Deploy Lifecycle Controller app %s in %s...\n", plan.ControllerApp, plan.Region)
	if err := deployFlyApp(ctx, deps.Runner, plan.ControllerApp, plan.Region, plan.ControllerDir, config.RenderControllerFlyTOML(plan.Region)); err != nil {
		return SetupResult{}, fmt.Errorf("deploy Lifecycle Controller: %w", err)
	}

	controllerURL := resolveControllerURL(ctrlApp, plan.ControllerApp)
	pairingPayload, err := pairing.FormatPayload(controllerURL, pairingSecret)
	if err != nil {
		return SetupResult{}, err
	}
	if err := printControllerPairing(out, controllerURL, pairingSecret, pairingPayload); err != nil {
		return SetupResult{}, err
	}

	var orcaPairingURL string
	if !opts.SkipHostBootstrap {
		orcaPairingURL, err = bootstrapOrcaHost(ctx, deps, out, plan.HostApp, hostMachine.ID, opts.GitHubPAT)
		if err != nil {
			return SetupResult{}, err
		}
	}

	if opts.Manifest != nil {
		if err := applyConfiguration(ctx, deps, out, plan.HostApp, opts.Manifest); err != nil {
			return SetupResult{}, err
		}
	}

	return SetupResult{
		ControllerApp:      plan.ControllerApp,
		ControllerURL:      controllerURL,
		HostApp:            plan.HostApp,
		Region:             plan.Region,
		RegionFallbackFrom: regionRes.FallbackFrom,
		ControllerVolumeID: ctrlVol.ID,
		HostID:             hostMachine.ID,
		HostVolumeID:       hostVol.ID,
		HostImage:          hostMachine.Image,
		PairingCode:        pairingSecret,
		PairingPayload:     pairingPayload,
		OrcaPairingURL:     orcaPairingURL,
	}, nil
}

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

func setHostHelperSecret(ctx context.Context, runner CommandRunner, hostApp, helperToken string) error {
	_, stderr, err := runner.Run(ctx, CommandSpec{
		Name:  "fly",
		Args:  []string{"secrets", "import", "--stage", "-a", hostApp},
		Stdin: strings.NewReader("ORCA_HOST_HELPER_TOKEN=" + helperToken + "\n"),
	})
	if err != nil {
		return fmt.Errorf("set Orca Host helper secret: %w (%s)", err, strings.TrimSpace(stderr))
	}
	return nil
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

// runFlyDeploy invokes `fly deploy` against the given app configuration file.
func runFlyDeploy(ctx context.Context, runner CommandRunner, appName, region, dir, configPath string) error {
	_, stderr, err := runner.Run(ctx, CommandSpec{
		Name: "fly",
		Args: []string{
			"deploy",
			"--config", configPath,
			"--app", appName,
			"--primary-region", region,
			"--ha=false",
			"--yes",
		},
		Dir: dir,
	})
	if err != nil {
		return fmt.Errorf("%w (%s)", err, strings.TrimSpace(stderr))
	}
	return nil
}

func deployFlyApp(ctx context.Context, runner CommandRunner, appName, region, dir, renderedTOML string) error {
	configPath := filepath.Join(dir, "fly.toml")
	cleanup := func() {}
	if region != config.DefaultRegion {
		tmp, err := os.CreateTemp(dir, ".fly-deploy-*.toml")
		if err != nil {
			return fmt.Errorf("create temp fly config: %w", err)
		}
		configPath = tmp.Name()
		cleanup = func() { _ = os.Remove(configPath) }
		if _, err := tmp.WriteString(renderedTOML); err != nil {
			_ = tmp.Close()
			cleanup()
			return fmt.Errorf("write temp fly config: %w", err)
		}
		if err := tmp.Close(); err != nil {
			cleanup()
			return fmt.Errorf("close temp fly config: %w", err)
		}
	}
	defer cleanup()

	return runFlyDeploy(ctx, runner, appName, region, dir, configPath)
}

func resolveHostMachine(ctx context.Context, fly FlyClient, hostApp, volumeID string) (flyapi.Machine, error) {
	machines, err := fly.ListMachines(ctx, hostApp)
	if err != nil {
		return flyapi.Machine{}, err
	}
	if len(machines) == 0 {
		return flyapi.Machine{}, fmt.Errorf("no Fly Machine found in %q after deploy", hostApp)
	}
	return pickMachine(machines, volumeID), nil
}

// pickMachine returns the machine that mounts volumeID, or the first machine
// when none matches.
func pickMachine(machines []flyapi.Machine, volumeID string) flyapi.Machine {
	for _, m := range machines {
		for _, v := range m.VolumeIDs {
			if v == volumeID {
				return m
			}
		}
	}
	return machines[0]
}

// manifestToolchainFingerprint returns the fingerprint of the manifest's
// Toolchain, or "" when there is no manifest or no toolchain to bake.
func manifestToolchainFingerprint(m *manifest.Manifest) string {
	if m == nil {
		return ""
	}
	return m.ToolchainFingerprint()
}

// provisionHostImage decides whether to build the Orca Host image and, when it
// must, deploys it. It returns the resolved host machine and whether the image
// was (re)built this run. On a first run (no machine) it always builds. On a
// re-run it rebuilds only when the manifest declares a Toolchain whose
// fingerprint differs from the one persisted in Host State; a Configuration-only
// change therefore never triggers a rebuild.
func provisionHostImage(ctx context.Context, deps Dependencies, out io.Writer, plan SetupPlan, volumeID, toolchainFP string, m *manifest.Manifest) (flyapi.Machine, bool, error) {
	machines, err := deps.Fly.ListMachines(ctx, plan.HostApp)
	if err != nil {
		return flyapi.Machine{}, false, err
	}

	if len(machines) == 0 {
		fmt.Fprintf(out, "Deploy Orca Host app %s in %s...\n", plan.HostApp, plan.Region)
		if err := deployHostImage(ctx, deps.Runner, plan.HostApp, plan.Region, plan.HostDir, m); err != nil {
			return flyapi.Machine{}, false, fmt.Errorf("deploy Orca Host: %w", err)
		}
		machine, err := resolveHostMachine(ctx, deps.Fly, plan.HostApp, volumeID)
		if err != nil {
			return flyapi.Machine{}, false, err
		}
		fmt.Fprintln(out, "Built Orca Host image.")
		return machine, true, nil
	}

	machine := pickMachine(machines, volumeID)

	if toolchainFP == "" {
		fmt.Fprintln(out, "Orca Host image is unchanged; skipped rebuild.")
		return machine, false, nil
	}

	// Bring the machine up so the persisted fingerprint can be read over SSH.
	if !strings.EqualFold(machine.State, "started") {
		if err := deps.Fly.StartMachine(ctx, plan.HostApp, machine.ID); err != nil {
			return flyapi.Machine{}, false, err
		}
		machine.State = "started"
	}

	persisted := readPersistedToolchainFingerprint(ctx, deps, plan.HostApp)
	if persisted == toolchainFP {
		fmt.Fprintln(out, "Orca Host image is unchanged; skipped rebuild.")
		return machine, false, nil
	}

	fmt.Fprintf(out, "Deploy Orca Host app %s in %s...\n", plan.HostApp, plan.Region)
	if err := deployHostImage(ctx, deps.Runner, plan.HostApp, plan.Region, plan.HostDir, m); err != nil {
		return flyapi.Machine{}, false, fmt.Errorf("deploy Orca Host: %w", err)
	}
	machine, err = resolveHostMachine(ctx, deps.Fly, plan.HostApp, volumeID)
	if err != nil {
		return flyapi.Machine{}, false, err
	}
	fmt.Fprintln(out, "Rebuilt Orca Host image (toolchain changed).")
	return machine, true, nil
}

// deployHostImage deploys the Orca Host image, baking the manifest's Toolchain
// into a generated Dockerfile when one is declared. The base Dockerfile is
// otherwise used unchanged.
func deployHostImage(ctx context.Context, runner CommandRunner, appName, region, dir string, m *manifest.Manifest) error {
	if m == nil || len(m.ToolchainPlan().Steps) == 0 {
		return deployFlyApp(ctx, runner, appName, region, dir, config.RenderHostFlyTOML(region))
	}

	plan := m.ToolchainPlan()
	base, err := os.ReadFile(filepath.Join(dir, "Dockerfile"))
	if err != nil {
		return fmt.Errorf("read Orca Host base Dockerfile: %w", err)
	}

	dockerfileTmp, err := os.CreateTemp(dir, ".Dockerfile.toolchain-*")
	if err != nil {
		return fmt.Errorf("create Orca Host toolchain Dockerfile: %w", err)
	}
	defer os.Remove(dockerfileTmp.Name())
	if _, err := dockerfileTmp.WriteString(plan.RenderDockerfile(string(base))); err != nil {
		_ = dockerfileTmp.Close()
		return fmt.Errorf("write Orca Host toolchain Dockerfile: %w", err)
	}
	if err := dockerfileTmp.Close(); err != nil {
		return fmt.Errorf("close Orca Host toolchain Dockerfile: %w", err)
	}

	tomlTmp, err := os.CreateTemp(dir, ".fly-deploy-*.toml")
	if err != nil {
		return fmt.Errorf("create temp fly config: %w", err)
	}
	defer os.Remove(tomlTmp.Name())
	renderedTOML := config.RenderHostFlyTOMLWithDockerfile(region, filepath.Base(dockerfileTmp.Name()))
	if _, err := tomlTmp.WriteString(renderedTOML); err != nil {
		_ = tomlTmp.Close()
		return fmt.Errorf("write temp fly config: %w", err)
	}
	if err := tomlTmp.Close(); err != nil {
		return fmt.Errorf("close temp fly config: %w", err)
	}

	return runFlyDeploy(ctx, runner, appName, region, dir, tomlTmp.Name())
}

// readPersistedToolchainFingerprint reads the Toolchain fingerprint last baked
// into the Orca Host image from Host State. It returns "" when none is present
// or it cannot be read, which callers treat as "no prior toolchain build".
func readPersistedToolchainFingerprint(ctx context.Context, deps Dependencies, hostApp string) string {
	stdout, _, err := runHostSSH(ctx, deps.Runner, hostApp, "cat "+toolchainFingerprintPath, nil, false, nil)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(stdout)
}

// writePersistedToolchainFingerprint records the Toolchain fingerprint of the
// image just deployed into Host State so the next run can decide rebuild-vs-skip.
func writePersistedToolchainFingerprint(ctx context.Context, deps Dependencies, hostApp, fp string) error {
	remote := fmt.Sprintf("mkdir -p %s && printf '%%s' %s > %s",
		hostStateConfigDir, posixSingleQuote(fp), toolchainFingerprintPath)
	_, stderr, err := runHostSSH(ctx, deps.Runner, hostApp, remote, nil, false, nil)
	if err != nil {
		return fmt.Errorf("persist toolchain fingerprint in Host State: %w (%s)", err, strings.TrimSpace(stderr))
	}
	return nil
}

func resolveControllerURL(app flyapi.App, appName string) string {
	host := strings.TrimSpace(app.Hostname)
	if host == "" {
		host = appName + ".fly.dev"
	}
	if strings.HasPrefix(host, "https://") || strings.HasPrefix(host, "http://") {
		return strings.TrimRight(host, "/")
	}
	return "https://" + strings.TrimRight(host, "/")
}

func printControllerPairing(out io.Writer, controllerURL, code, payload string) error {
	qr, err := pairing.RenderTerminalQR(payload)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "")
	fmt.Fprintln(out, "=== Controller Pairing ===")
	fmt.Fprintln(out, "Scan this QR code in the Lifecycle App:")
	fmt.Fprint(out, qr)
	fmt.Fprintf(out, "Manual URL:  %s\n", controllerURL)
	fmt.Fprintf(out, "Manual Code: %s\n", code)
	fmt.Fprintf(out, "QR Payload:  %s\n", payload)
	fmt.Fprintln(out, "")
	return nil
}

func bootstrapOrcaHost(ctx context.Context, deps Dependencies, out io.Writer, hostApp, hostMachineID, patFlag string) (string, error) {
	if err := ensureOrcaRelayAuth(ctx, deps, out, hostApp); err != nil {
		return "", err
	}
	patConfigured, err := setupGitHubPAT(ctx, deps, out, hostApp, patFlag)
	if err != nil {
		return "", err
	}
	if patConfigured {
		if err := deps.Fly.RestartMachine(ctx, hostApp, hostMachineID); err != nil {
			return "", err
		}
		fmt.Fprintln(out, "Restarted Orca Host so running orca-ide inherits GH_TOKEN.")
	}
	return createOrcaPairingOffer(ctx, deps.Runner, out, hostApp)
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

func setupGitHubPAT(ctx context.Context, deps Dependencies, out io.Writer, hostApp, patFlag string) (bool, error) {
	pat := strings.TrimSpace(patFlag)
	if pat == "" && deps.In != nil {
		fmt.Fprintln(out, "Create a fine-grained GitHub PAT for selected repositories with Contents (read/write) and Pull requests (read/write):")
		fmt.Fprintln(out, "https://github.com/settings/personal-access-tokens/new?name=hosted-orca-host&contents=write&pull_requests=write")
		fmt.Fprint(out, "Enter fine-grained GitHub PAT (leave empty to skip): ")
		reader := bufio.NewReader(deps.In)
		line, err := reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return false, fmt.Errorf("read GitHub PAT: %w", err)
		}
		pat = strings.TrimSpace(line)
	}
	if pat == "" {
		fmt.Fprintln(out, "Skipped GitHub PAT setup.")
		return false, nil
	}

	envContent := fmt.Sprintf("export GH_TOKEN=%s\n", posixSingleQuote(pat))
	remoteScript := strings.Join([]string{
		"mkdir -p /data/home/.config/orca-host",
		"umask 077",
		"cat > /data/home/.config/orca-host/env",
		"chmod 600 /data/home/.config/orca-host/env",
		`for rc in /data/home/.profile /data/home/.bashrc; do grep -qsF '/data/home/.config/orca-host/env' "$rc" || printf '\n[ -f /data/home/.config/orca-host/env ] && . /data/home/.config/orca-host/env\n' >> "$rc"; done`,
		". /data/home/.config/orca-host/env",
		"gh auth setup-git",
	}, " && ")

	_, stderr, err := runHostSSH(ctx, deps.Runner, hostApp, remoteScript, strings.NewReader(envContent), false, nil)
	if err != nil {
		return false, fmt.Errorf("persist GitHub PAT in Host State: %w (%s)", err, strings.TrimSpace(stderr))
	}
	fmt.Fprintln(out, "Saved GH_TOKEN in Host State and ran gh auth setup-git.")
	return true, nil
}

func createOrcaPairingOffer(ctx context.Context, runner CommandRunner, out io.Writer, hostApp string) (string, error) {
	stdout, stderr, err := runHostSSH(ctx, runner, hostApp, "orca-ide pair --mobile --relay --json", nil, false, nil)
	if err != nil {
		return "", fmt.Errorf("create initial Orca Pairing offer: %w (%s)", err, strings.TrimSpace(stderr))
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
	var parsed map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(rawJSON)), &parsed); err != nil {
		return ""
	}
	for _, key := range []string{"pairingUrl", "pairing_url", "url"} {
		if val, ok := parsed[key].(string); ok && strings.TrimSpace(val) != "" {
			return strings.TrimSpace(val)
		}
	}
	return ""
}

func posixSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
