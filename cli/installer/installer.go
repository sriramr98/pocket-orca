// Package installer provisions and configures a Hosted Orca Installation on Fly.io.
package installer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hosted-orca/cli/config"
	"github.com/hosted-orca/cli/flyapi"
	"github.com/hosted-orca/cli/manifest"
	"github.com/hosted-orca/cli/pairing"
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
	// volume) where the Host CLI persists Orca Host metadata.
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
	ControllerImage   string
	HostImage         string
	GitHubPAT         string
	HostSecrets       map[string]string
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
	ControllerImage        string
	HostImage              string
	ControllerVolumeName   string
	ControllerVolumeSizeGB int
	HostVolumeName         string
	HostVolumeSizeGB       int
}

// ProvisionedInfo carries resolved Installation metadata once both Fly Apps exist.
type ProvisionedInfo struct {
	Region        string
	ControllerURL string
}

// Dependencies holds the external clients and streams used by Run.
type Dependencies struct {
	Fly           FlyClient
	Runner        CommandRunner
	In            io.Reader
	Out           io.Writer
	RetryInterval time.Duration
	OnProvisioned func(ProvisionedInfo) error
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
		ControllerImage:        strings.TrimSpace(opts.ControllerImage),
		HostImage:              strings.TrimSpace(opts.HostImage),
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

	hostSecrets := cloneStringMap(opts.HostSecrets)
	if pat := strings.TrimSpace(opts.GitHubPAT); pat != "" {
		hostSecrets["GH_TOKEN"] = pat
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
		return SetupResult{}, wrapEnsureAppError(plan.ControllerApp, err)
	}
	if _, err := deps.Fly.EnsureApp(ctx, flyapi.EnsureAppRequest{
		Name:    plan.HostApp,
		OrgSlug: plan.OrgSlug,
		Network: plan.HostNetwork,
	}); err != nil {
		return SetupResult{}, wrapEnsureAppError(plan.HostApp, err)
	}

	controllerURL := resolveControllerURL(ctrlApp, plan.ControllerApp)
	if deps.OnProvisioned != nil {
		if err := deps.OnProvisioned(ProvisionedInfo{
			Region:        plan.Region,
			ControllerURL: controllerURL,
		}); err != nil {
			return SetupResult{}, err
		}
	}

	flyHostSecrets := cloneStringMap(hostSecrets)
	if opts.Manifest != nil && opts.Manifest.Configuration != nil && opts.Manifest.Configuration.AutoSleepMinutes != nil {
		flyHostSecrets["ORCA_AUTO_SLEEP_MINUTES"] = strconv.Itoa(*opts.Manifest.Configuration.AutoSleepMinutes)
	}

	helperToken, _, err := pairing.NewSecret()
	if err != nil {
		return SetupResult{}, err
	}
	stagedHostSecrets := cloneStringMap(flyHostSecrets)
	stagedHostSecrets["ORCA_HOST_HELPER_TOKEN"] = helperToken
	if err := setHostSecrets(ctx, deps.Runner, plan.HostApp, stagedHostSecrets, true); err != nil {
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

	hostMachine, rebuilt, toolchainFP, err := provisionHostImage(ctx, deps, out, plan, hostVol.ID, opts.Manifest)
	if err != nil {
		return SetupResult{}, err
	}

	if !rebuilt && len(flyHostSecrets) > 0 {
		if err := setHostSecrets(ctx, deps.Runner, plan.HostApp, flyHostSecrets, false); err != nil {
			return SetupResult{}, err
		}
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
	if err := deployController(ctx, deps.Runner, plan); err != nil {
		return SetupResult{}, fmt.Errorf("deploy Lifecycle Controller: %w", err)
	}

	pairingPayload, err := pairing.FormatPayload(controllerURL, pairingSecret)
	if err != nil {
		return SetupResult{}, err
	}
	if err := printControllerPairing(out, controllerURL, pairingSecret, pairingPayload); err != nil {
		return SetupResult{}, err
	}

	var orcaPairingURL string
	if !opts.SkipHostBootstrap {
		orcaPairingURL, err = bootstrapOrcaHost(ctx, deps, out, plan.HostApp, hostMachine.ID, hostSecrets, rebuilt)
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

func wrapEnsureAppError(appName string, err error) error {
	msg := err.Error()
	if strings.Contains(msg, "422") || strings.Contains(msg, "409") || strings.Contains(msg, "403") || strings.Contains(strings.ToLower(msg), "already") {
		return fmt.Errorf("Fly App %q is already taken or unavailable; choose a different Installation name with --name (%w)", appName, err)
	}
	return err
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
