package main

import (
	"bufio"
	"errors"
	"fmt"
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
		Short: "Create or update an Installation (reads ./host.yaml by default)",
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

	hostSecrets, err := resolveManifestCredentials(hostManifest, deps.homeDir)
	if err != nil {
		return err
	}

	ctx := cmd.Context()
	flyClient, err := buildFlyClient(ctx, flags.flyToken, deps)
	if err != nil {
		return err
	}

	ctrlImage, hostImage, repoRoot := resolveImageSources(
		flags.localBuild,
		flags.repoRoot,
		flags.controllerImg,
		flags.hostImg,
		deps.getenv,
	)
	if repoRoot != "" && !flags.localBuild {
		fmt.Fprintln(cmd.OutOrStdout(), "Using local controller/ and host/ Dockerfiles (dev build).")
	}

	result, err := installer.Run(ctx, installer.Dependencies{
		Fly:    flyClient,
		Runner: deps.runner,
		In:     bufio.NewReader(cmd.InOrStdin()),
		Out:    cmd.OutOrStdout(),
	}, installer.Options{
		ControllerApp:     inst.ControllerApp,
		HostApp:           inst.HostApp,
		OrgSlug:           inst.OrgSlug,
		Region:            inst.Region,
		HostVolumeSizeGB:  inst.HostVolumeSizeGB,
		RepoRoot:          repoRoot,
		ControllerImage:   ctrlImage,
		HostImage:         hostImage,
		GitHubPAT:         flags.githubPAT,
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

	out := cmd.OutOrStdout()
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

func resolveManifestCredentials(m *manifest.Manifest, homeDir string) (map[string]string, error) {
	if m == nil || len(m.Credentials) == 0 {
		return nil, nil
	}
	secrets := make(map[string]string)
	for _, cred := range m.Credentials {
		if cred.Path == "" {
			continue
		}
		val, err := userconfig.ReadSecretFile(cred.Path, homeDir)
		if err != nil {
			return nil, fmt.Errorf("load credential %s from %s: %w", cred.Name, cred.Path, err)
		}
		secrets[cred.Name] = val
	}
	if len(secrets) == 0 {
		return nil, nil
	}
	return secrets, nil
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
