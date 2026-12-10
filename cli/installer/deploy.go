package installer

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/hosted-orca/cli/config"
	"github.com/hosted-orca/cli/flyapi"
	"github.com/hosted-orca/cli/manifest"
)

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

// provisionHostImage decides whether to build the Orca Host image and, when it
// must, deploys it. It returns the resolved host machine, whether the image was
// (re)built this run, and the manifest Toolchain fingerprint. On a first run
// (no machine) it always builds. On a re-run it rebuilds only when the manifest
// declares a Toolchain whose fingerprint differs from the one persisted in Host
// State; a Configuration-only change therefore never triggers a rebuild.
func provisionHostImage(ctx context.Context, deps Dependencies, out io.Writer, plan SetupPlan, volumeID string, m *manifest.Manifest) (flyapi.Machine, bool, string, error) {
	toolchainFP := ""
	if m != nil {
		toolchainFP = m.ToolchainFingerprint()
	}

	machines, err := deps.Fly.ListMachines(ctx, plan.HostApp)
	if err != nil {
		return flyapi.Machine{}, false, "", err
	}

	if len(machines) == 0 {
		fmt.Fprintf(out, "Deploy Orca Host app %s in %s...\n", plan.HostApp, plan.Region)
		if err := deployHostImage(ctx, deps.Runner, plan.HostApp, plan.Region, plan.HostDir, plan.HostImage, m); err != nil {
			return flyapi.Machine{}, false, "", fmt.Errorf("deploy Orca Host: %w", err)
		}
		machine, err := resolveHostMachine(ctx, deps.Fly, plan.HostApp, volumeID)
		if err != nil {
			return flyapi.Machine{}, false, "", err
		}
		if plan.HostImage != "" && (m == nil || len(m.ToolchainPlan().Steps) == 0) {
			fmt.Fprintln(out, "Deployed pre-built Orca Host image.")
		} else {
			fmt.Fprintln(out, "Built Orca Host image.")
		}
		return machine, true, toolchainFP, nil
	}

	machine := pickMachine(machines, volumeID)

	if toolchainFP == "" {
		fmt.Fprintln(out, "Orca Host image is unchanged; skipped rebuild.")
		return machine, false, toolchainFP, nil
	}

	// Bring the machine up so the persisted fingerprint can be read over SSH.
	if !strings.EqualFold(machine.State, "started") {
		if err := deps.Fly.StartMachine(ctx, plan.HostApp, machine.ID); err != nil {
			return flyapi.Machine{}, false, "", err
		}
		machine.State = "started"
	}

	persisted := readPersistedToolchainFingerprint(ctx, deps, plan.HostApp)
	if persisted == toolchainFP {
		fmt.Fprintln(out, "Orca Host image is unchanged; skipped rebuild.")
		return machine, false, toolchainFP, nil
	}

	fmt.Fprintf(out, "Deploy Orca Host app %s in %s...\n", plan.HostApp, plan.Region)
	if err := deployHostImage(ctx, deps.Runner, plan.HostApp, plan.Region, plan.HostDir, plan.HostImage, m); err != nil {
		return flyapi.Machine{}, false, "", fmt.Errorf("deploy Orca Host: %w", err)
	}
	machine, err = resolveHostMachine(ctx, deps.Fly, plan.HostApp, volumeID)
	if err != nil {
		return flyapi.Machine{}, false, "", err
	}
	fmt.Fprintln(out, "Rebuilt Orca Host image (toolchain changed).")
	return machine, true, toolchainFP, nil
}

func deployController(ctx context.Context, runner CommandRunner, plan SetupPlan) error {
	if plan.ControllerImage == "" {
		return deployFlyApp(ctx, runner, plan.ControllerApp, plan.Region, plan.ControllerDir, config.RenderControllerFlyTOML(plan.Region))
	}
	tmpDir, err := os.MkdirTemp("", "orca-controller-deploy-*")
	if err != nil {
		return fmt.Errorf("create temp deploy dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	tomlPath := filepath.Join(tmpDir, "fly.toml")
	if err := os.WriteFile(tomlPath, []byte(config.RenderControllerFlyTOMLWithImage(plan.Region, plan.ControllerImage)), 0o600); err != nil {
		return fmt.Errorf("write temp fly config: %w", err)
	}
	return runFlyDeploy(ctx, runner, plan.ControllerApp, plan.Region, tmpDir, tomlPath)
}

// deployHostImage deploys the Orca Host image, baking the manifest's Toolchain
// into a generated Dockerfile when one is declared.
func deployHostImage(ctx context.Context, runner CommandRunner, appName, region, dir, hostImage string, m *manifest.Manifest) error {
	var plan manifest.ToolchainPlan
	if m != nil {
		plan = m.ToolchainPlan()
	}
	if len(plan.Steps) == 0 {
		if hostImage != "" {
			tmpDir, err := os.MkdirTemp("", "orca-host-deploy-*")
			if err != nil {
				return fmt.Errorf("create temp deploy dir: %w", err)
			}
			defer os.RemoveAll(tmpDir)

			tomlPath := filepath.Join(tmpDir, "fly.toml")
			if err := os.WriteFile(tomlPath, []byte(config.RenderHostFlyTOMLWithImage(region, hostImage)), 0o600); err != nil {
				return fmt.Errorf("write temp fly config: %w", err)
			}
			return runFlyDeploy(ctx, runner, appName, region, tmpDir, tomlPath)
		}
		return deployFlyApp(ctx, runner, appName, region, dir, config.RenderHostFlyTOML(region))
	}

	var base string
	buildDir := dir
	if hostImage != "" {
		tmpDir, err := os.MkdirTemp("", "orca-host-toolchain-*")
		if err != nil {
			return fmt.Errorf("create temp deploy dir: %w", err)
		}
		defer os.RemoveAll(tmpDir)
		buildDir = tmpDir
		base = fmt.Sprintf("FROM %s\n", hostImage)
	} else {
		rawBase, err := os.ReadFile(filepath.Join(dir, "Dockerfile"))
		if err != nil {
			return fmt.Errorf("read Orca Host base Dockerfile: %w", err)
		}
		base = string(rawBase)
	}

	dockerfileTmp, err := os.CreateTemp(buildDir, ".Dockerfile.toolchain-*")
	if err != nil {
		return fmt.Errorf("create Orca Host toolchain Dockerfile: %w", err)
	}
	defer os.Remove(dockerfileTmp.Name())
	if _, err := dockerfileTmp.WriteString(plan.RenderDockerfile(base)); err != nil {
		_ = dockerfileTmp.Close()
		return fmt.Errorf("write Orca Host toolchain Dockerfile: %w", err)
	}
	if err := dockerfileTmp.Close(); err != nil {
		return fmt.Errorf("close Orca Host toolchain Dockerfile: %w", err)
	}

	tomlTmp, err := os.CreateTemp(buildDir, ".fly-deploy-*.toml")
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

	return runFlyDeploy(ctx, runner, appName, region, buildDir, tomlTmp.Name())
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
