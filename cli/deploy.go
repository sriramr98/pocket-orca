package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/hosted-orca/cli/config"
	"github.com/hosted-orca/cli/installer"
	"github.com/hosted-orca/cli/manifest"
	"github.com/hosted-orca/cli/userconfig"
	"github.com/spf13/cobra"
)

type deployFlags struct {
	name          string
	org           string
	region        string
	hostVolumeGB  int
	manifestPath  string
	localBuild    bool
	controllerImg string
	hostImg       string
	repoRoot      string
	flyToken      string
	githubPAT     string
	skipBootstrap bool
}

func newDeployCmd(deps cliDeps) *cobra.Command {
	var flags deployFlags

	cmd := &cobra.Command{
		Use:   "deploy",
		Short: "Create an Installation from host.yaml or update an existing Installation",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runDeployCmd(cmd, flags, deps)
		},
	}

	f := cmd.Flags()
	f.StringVarP(&flags.name, "name", "n", "", "Installation name (auto-generated if omitted on first deploy)")
	f.StringVar(&flags.org, "org", "", "Fly organization slug (default personal)")
	f.StringVar(&flags.region, "region", "", "Fly region: sin or bom (default sin)")
	f.IntVar(&flags.hostVolumeGB, "host-volume-gb", 0, "Orca Host Fly Volume size in GB (default 5)")
	f.StringVar(&flags.manifestPath, "manifest", "", "Path to Host Manifest (defaults to ./host.yaml if present)")
	f.BoolVar(&flags.localBuild, "local-build", false, "Build controller/ and host/ from local repo instead of pre-built images")
	f.StringVar(&flags.controllerImg, "controller-image", "", "Pre-built Lifecycle Controller container image")
	f.StringVar(&flags.hostImg, "host-image", "", "Pre-built base Orca Host container image")
	f.StringVar(&flags.repoRoot, "repo-root", "", "Path to Hosted Orca repository root (for --local-build)")
	f.StringVar(&flags.flyToken, "fly-token", "", "Fly API token (defaults to FLY_API_TOKEN or fly auth token)")
	f.StringVar(&flags.githubPAT, "github-pat", "", "Fine-grained GitHub PAT for selected repositories")
	f.BoolVar(&flags.skipBootstrap, "skip-host-bootstrap", false, "Skip remote Orca Relay, GitHub PAT, and Orca Pairing steps")
	registerNameFlagCompletion(cmd, deps)

	return cmd
}

func runDeployCmd(cmd *cobra.Command, flags deployFlags, deps cliDeps) error {
	cfgPath, cfg, err := loadUserConfig(deps)
	if err != nil {
		return err
	}

	manifestCandidate := resolveInputManifestPath(flags.manifestPath, deps)
	inst, err := resolveOrCreateInstallation(cfg, flags.name, manifestCandidate, flags.org, flags.region, flags.hostVolumeGB)
	if err != nil {
		return err
	}

	hostManifest, resolvedManifest, err := loadManifestForDeploy(manifestCandidate, inst.ManifestPath)
	if err != nil {
		return err
	}
	if resolvedManifest != "" {
		inst.ManifestPath = resolvedManifest
	}

	out := cmd.OutOrStdout()
	in := cmd.InOrStdin()
	var prompter initPrompter
	if isInteractiveTTY(in, out) {
		prompter = &huhPrompter{in: in, out: out}
	} else {
		br := bufio.NewReader(in)
		in = br
		prompter = newLinePrompter(br, out)
	}

	ctx := cmd.Context()
	flyClient, err := buildFlyClient(ctx, flags.flyToken, deps)
	if err != nil {
		return err
	}

	existingHost := false
	if machines, listErr := flyClient.ListMachines(ctx, inst.HostApp); listErr == nil && len(machines) > 0 {
		existingHost = true
	}

	hostSecrets, updatedManifest, updatedPath, err := resolveAndPersistDeploySecrets(
		hostManifest,
		resolvedManifest,
		manifestCandidate,
		existingHost,
		flags.githubPAT,
		flags.skipBootstrap,
		prompter,
		deps,
		out,
	)
	if err != nil {
		return err
	}
	if updatedManifest != nil {
		hostManifest = updatedManifest
	}
	if updatedPath != "" {
		inst.ManifestPath = updatedPath
	}

	ctrlImage, hostImage, repoRoot := resolveImageSources(
		flags.localBuild,
		flags.repoRoot,
		flags.controllerImg,
		flags.hostImg,
		deps.getenv,
	)
	if repoRoot != "" && !flags.localBuild {
		fmt.Fprintln(out, "Using local controller/ and host/ Dockerfiles (dev build).")
	}

	result, err := installer.Run(ctx, installer.Dependencies{
		Fly:    flyClient,
		Runner: deps.runner,
		In:     in,
		Out:    out,
		OnProvisioned: func(info installer.ProvisionedInfo) error {
			inst.ControllerURL = info.ControllerURL
			inst.Region = info.Region
			cfg.Put(inst)
			if err := userconfig.Save(cfgPath, cfg); err != nil {
				return err
			}
			fmt.Fprintf(out, "Saved Installation %s in %s.\n", inst.Name, cfgPath)
			return nil
		},
	}, installer.Options{
		ControllerApp:     inst.ControllerApp,
		HostApp:           inst.HostApp,
		OrgSlug:           inst.OrgSlug,
		Region:            inst.Region,
		HostVolumeSizeGB:  inst.HostVolumeSizeGB,
		RepoRoot:          repoRoot,
		ControllerImage:   ctrlImage,
		HostImage:         hostImage,
		HostSecrets:       hostSecrets,
		SkipHostBootstrap: flags.skipBootstrap,
		Manifest:          hostManifest,
	})
	if err != nil {
		return err
	}

	inst.ControllerURL = result.ControllerURL
	inst.Region = result.Region
	cfg.Put(inst)
	if err := userconfig.Save(cfgPath, cfg); err != nil {
		return err
	}

	fmt.Fprintln(out, "Setup complete.")
	fmt.Fprintf(out, "Installation:         %s (saved in %s)\n", inst.Name, cfgPath)
	fmt.Fprintf(out, "Lifecycle Controller: %s (%s)\n", result.ControllerApp, result.ControllerURL)
	fmt.Fprintf(out, "Orca Host:            %s (machine %s, volume %s)\n", result.HostApp, result.HostID, result.HostVolumeID)
	return nil
}

func resolveOrCreateInstallation(
	cfg userconfig.Config,
	nameFlag, manifestCandidate, orgFlag, regionFlag string,
	hostVolumeGBFlag int,
) (userconfig.Installation, error) {
	inst, isExisting := resolveTargetForDeploy(cfg, nameFlag, manifestCandidate)
	if !isExisting {
		if strings.TrimSpace(manifestCandidate) == "" {
			return userconfig.Installation{}, missingManifestForNewInstallationError(cfg, nameFlag)
		}
		name := strings.TrimSpace(nameFlag)
		if name == "" {
			var err error
			name, err = userconfig.GenerateName()
			if err != nil {
				return userconfig.Installation{}, err
			}
		}
		ctrlApp, hostApp := userconfig.DeriveAppNames(name)
		inst = userconfig.Installation{
			Name:             name,
			ControllerApp:    ctrlApp,
			HostApp:          hostApp,
			OrgSlug:          "personal",
			Region:           config.DefaultRegion,
			HostVolumeSizeGB: 5,
		}
	}

	if trimmed := strings.TrimSpace(orgFlag); trimmed != "" {
		inst.OrgSlug = trimmed
	}
	if trimmed := strings.TrimSpace(regionFlag); trimmed != "" {
		inst.Region = trimmed
	}
	validatedRegion, err := config.ValidateRegion(inst.Region)
	if err != nil {
		return userconfig.Installation{}, err
	}
	inst.Region = validatedRegion

	if hostVolumeGBFlag > 0 {
		inst.HostVolumeSizeGB = hostVolumeGBFlag
	}
	if inst.HostVolumeSizeGB <= 0 {
		return userconfig.Installation{}, errors.New("Orca Host Fly Volume size must be greater than 0 GB")
	}
	return inst, nil
}

func missingManifestForNewInstallationError(cfg userconfig.Config, nameFlag string) error {
	saved := cfg.SortedNames()
	trimmedName := strings.TrimSpace(nameFlag)
	if trimmedName != "" {
		if len(saved) > 0 {
			return fmt.Errorf("Installation %q does not exist and no host.yaml exists in this folder; run `orca-host init` to create host.yaml, pass `--manifest <path>`, or target an existing Installation with `--name` (saved: %s)", trimmedName, strings.Join(saved, ", "))
		}
		return fmt.Errorf("Installation %q does not exist and no host.yaml exists in this folder; run `orca-host init` to create host.yaml or pass `--manifest <path>`", trimmedName)
	}
	if len(saved) > 0 {
		return fmt.Errorf("no host.yaml exists for a new Installation; run `orca-host init` to create host.yaml, pass `--manifest <path>`, or target an existing Installation with `--name` (saved: %s)", strings.Join(saved, ", "))
	}
	return errors.New("no host.yaml exists for a new Installation; run `orca-host init` to create host.yaml or pass `--manifest <path>`")
}

func resolveTargetForDeploy(cfg userconfig.Config, nameFlag, manifestCandidate string) (userconfig.Installation, bool) {
	if trimmed := strings.TrimSpace(nameFlag); trimmed != "" {
		inst, ok := cfg.Installations[trimmed]
		return inst, ok
	}
	if strings.TrimSpace(manifestCandidate) != "" {
		return cfg.FindByManifestPath(manifestCandidate)
	}
	if cfg.Current != "" {
		inst, ok := cfg.Installations[cfg.Current]
		return inst, ok
	}
	return userconfig.Installation{}, false
}

func resolveInputManifestPath(flagPath string, deps cliDeps) string {
	if trimmed := strings.TrimSpace(flagPath); trimmed != "" {
		if !filepath.IsAbs(trimmed) {
			if wd := resolveWorkDir(deps); wd != "" {
				return filepath.Join(wd, trimmed)
			}
		}
		return trimmed
	}
	return detectLocalManifestPath(deps)
}

func loadManifestForDeploy(manifestCandidate, savedPath string) (*manifest.Manifest, string, error) {
	resolved := resolveManifestPath(manifestCandidate, savedPath)
	if resolved == "" {
		return nil, "", nil
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return nil, "", fmt.Errorf("read Host Manifest %s: %w", resolved, err)
	}
	parsed, err := manifest.Parse(data)
	if err != nil {
		return nil, "", err
	}
	absPath, absErr := filepath.Abs(resolved)
	if absErr != nil {
		return &parsed, resolved, nil
	}
	return &parsed, absPath, nil
}

func resolveAndPersistDeploySecrets(
	hostManifest *manifest.Manifest,
	manifestPath, manifestCandidate string,
	existingHost bool,
	githubPATFlag string,
	skipBootstrap bool,
	prompter initPrompter,
	deps cliDeps,
	out io.Writer,
) (map[string]string, *manifest.Manifest, string, error) {
	secrets := make(map[string]string)
	var toLink []manifest.Credential
	sawGHToken := false

	if hostManifest != nil {
		for _, cred := range hostManifest.Credentials {
			if cred.Type == "login" {
				continue
			}
			if cred.Name == "GH_TOKEN" {
				sawGHToken = true
			}

			targetPath := cred.Path
			if targetPath == "" {
				targetPath = userconfig.DefaultSecretPath(cred.Name)
			}

			if cred.Name == "GH_TOKEN" && strings.TrimSpace(githubPATFlag) != "" {
				val := strings.TrimSpace(githubPATFlag)
				if err := userconfig.WriteSecretFile(targetPath, val, deps.homeDir); err != nil {
					return nil, nil, "", err
				}
				fmt.Fprintf(out, "Saved secret %s to %s (mode 0600).\n", cred.Name, targetPath)
				secrets[cred.Name] = val
				if cred.Path == "" {
					toLink = append(toLink, manifest.Credential{Name: cred.Name, Type: cred.Type, Path: targetPath})
				}
				continue
			}

			if cred.Path != "" {
				val, readErr := userconfig.ReadSecretFile(cred.Path, deps.homeDir)
				if readErr == nil {
					secrets[cred.Name] = val
					continue
				}
				if skipBootstrap {
					return nil, nil, "", fmt.Errorf("load credential %s from %s: %w", cred.Name, cred.Path, readErr)
				}
				val, promptErr := promptForSecret(prompter, cred.Name, cred.Type, fmt.Sprintf("Secret file %s is missing or empty.", cred.Path))
				if promptErr != nil {
					return nil, nil, "", promptErr
				}
				if val == "" {
					return nil, nil, "", fmt.Errorf("load credential %s from %s: %w", cred.Name, cred.Path, readErr)
				}
				if err := userconfig.WriteSecretFile(cred.Path, val, deps.homeDir); err != nil {
					return nil, nil, "", err
				}
				fmt.Fprintf(out, "Saved secret %s to %s (mode 0600).\n", cred.Name, cred.Path)
				secrets[cred.Name] = val
				continue
			}

			if skipBootstrap {
				continue
			}
			val, promptErr := promptForSecret(prompter, cred.Name, cred.Type, "")
			if promptErr != nil {
				return nil, nil, "", promptErr
			}
			if val == "" {
				continue
			}
			if err := userconfig.WriteSecretFile(targetPath, val, deps.homeDir); err != nil {
				return nil, nil, "", err
			}
			fmt.Fprintf(out, "Saved secret %s to %s (mode 0600).\n", cred.Name, targetPath)
			secrets[cred.Name] = val
			toLink = append(toLink, manifest.Credential{Name: cred.Name, Type: cred.Type, Path: targetPath})
		}
	}

	if !sawGHToken {
		val := strings.TrimSpace(githubPATFlag)
		if val == "" && !skipBootstrap && !existingHost {
			var promptErr error
			val, promptErr = promptForSecret(prompter, "GH_TOKEN", "pat", "")
			if promptErr != nil {
				return nil, nil, "", promptErr
			}
		}
		if val != "" {
			targetPath := userconfig.DefaultSecretPath("GH_TOKEN")
			if err := userconfig.WriteSecretFile(targetPath, val, deps.homeDir); err != nil {
				return nil, nil, "", err
			}
			fmt.Fprintf(out, "Saved secret GH_TOKEN to %s (mode 0600).\n", targetPath)
			secrets["GH_TOKEN"] = val
			toLink = append(toLink, manifest.Credential{Name: "GH_TOKEN", Type: "pat", Path: targetPath})
		}
	}

	var updatedManifest *manifest.Manifest
	var updatedPath string
	if len(toLink) > 0 {
		targetManifest := manifestPath
		if targetManifest == "" {
			if strings.TrimSpace(manifestCandidate) != "" {
				targetManifest = manifestCandidate
			} else {
				targetManifest = filepath.Join(resolveWorkDir(deps), "host.yaml")
			}
		}

		var existingBytes []byte
		existed := true
		data, readErr := os.ReadFile(targetManifest)
		if readErr != nil {
			if !errors.Is(readErr, os.ErrNotExist) {
				return nil, nil, "", fmt.Errorf("read Host Manifest %s: %w", targetManifest, readErr)
			}
			existed = false
		} else {
			existingBytes = data
		}

		updatedBytes := existingBytes
		for _, cred := range toLink {
			var upsertErr error
			updatedBytes, upsertErr = manifest.UpsertCredential(updatedBytes, cred)
			if upsertErr != nil {
				return nil, nil, "", fmt.Errorf("update Host Manifest %s: %w", targetManifest, upsertErr)
			}
		}

		if dir := filepath.Dir(targetManifest); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, nil, "", fmt.Errorf("create directory for %s: %w", targetManifest, err)
			}
		}
		if err := os.WriteFile(targetManifest, updatedBytes, 0o644); err != nil {
			return nil, nil, "", fmt.Errorf("write Host Manifest %s: %w", targetManifest, err)
		}

		parsed, parseErr := manifest.Parse(updatedBytes)
		if parseErr != nil {
			return nil, nil, "", parseErr
		}
		updatedManifest = &parsed
		absPath, absErr := filepath.Abs(targetManifest)
		if absErr != nil {
			updatedPath = targetManifest
		} else {
			updatedPath = absPath
		}
		if existed {
			fmt.Fprintf(out, "Updated %s to link saved secrets.\n", updatedPath)
		} else {
			fmt.Fprintf(out, "Created %s and linked saved secrets.\n", updatedPath)
		}
	}

	if len(secrets) == 0 {
		secrets = nil
	}
	return secrets, updatedManifest, updatedPath, nil
}

func promptForSecret(prompter initPrompter, name, credType, reason string) (string, error) {
	if name == "GH_TOKEN" {
		desc := "Create a fine-grained PAT with Contents & Pull requests read/write: https://github.com/settings/personal-access-tokens/new?name=hosted-orca-host&contents=write&pull_requests=write"
		if reason != "" {
			desc = reason + "\n" + desc
		}
		return prompter.SecretInput("GitHub PAT (GH_TOKEN)", desc, "github_pat_...")
	}
	desc := reason
	if desc == "" {
		desc = fmt.Sprintf("Enter value for %s.", name)
	}
	return prompter.SecretInput(fmt.Sprintf("Secret %s (%s)", name, credType), desc, "")
}

func resolveManifestPath(manifestCandidate, savedPath string) string {
	if trimmed := strings.TrimSpace(manifestCandidate); trimmed != "" {
		return trimmed
	}
	if trimmed := strings.TrimSpace(savedPath); trimmed != "" {
		if _, err := os.Stat(trimmed); err == nil {
			return trimmed
		}
	}
	return ""
}

func resolveImageSources(
	localBuild bool,
	repoRootFlag, controllerImgFlag, hostImgFlag string,
	getenv func(string) string,
) (ctrlImage, hostImage, repoRoot string) {
	cwd, _ := os.Getwd()
	if localBuild {
		return "", "", resolveRepoRoot(repoRootFlag, cwd)
	}
	explicitCtrl := firstNonEmpty(controllerImgFlag, getenv("ORCA_CONTROLLER_IMAGE"))
	explicitHost := firstNonEmpty(hostImgFlag, getenv("ORCA_HOST_IMAGE"))
	if explicitCtrl == "" && explicitHost == "" && version == "dev" {
		if detected := detectRepoRoot(repoRootFlag, cwd); detected != "" {
			return "", "", detected
		}
	}
	ctrlImage = firstNonEmpty(explicitCtrl, config.DefaultControllerImage)
	hostImage = firstNonEmpty(explicitHost, config.DefaultHostImage)
	return ctrlImage, hostImage, ""
}

func detectRepoRoot(flagRoot, cwd string) string {
	if trimmed := strings.TrimSpace(flagRoot); trimmed != "" {
		return trimmed
	}
	for _, candidate := range []string{cwd, filepath.Dir(cwd)} {
		if candidate != "" && hasRepoMarkers(candidate) {
			return candidate
		}
	}
	return ""
}

func resolveRepoRoot(flagRoot, cwd string) string {
	if detected := detectRepoRoot(flagRoot, cwd); detected != "" {
		return detected
	}
	return "."
}

func hasRepoMarkers(dir string) bool {
	for _, rel := range []string{
		filepath.Join("controller", "fly.toml"),
		filepath.Join("host", "fly.toml"),
	} {
		if _, err := os.Stat(filepath.Join(dir, rel)); err != nil {
			return false
		}
	}
	return true
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
