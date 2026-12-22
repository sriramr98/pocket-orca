package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hosted-orca/cli/awsinstaller"
	"github.com/hosted-orca/cli/config"
	"github.com/hosted-orca/cli/installer"
	"github.com/hosted-orca/cli/manifest"
	"github.com/hosted-orca/cli/userconfig"
	"github.com/spf13/cobra"
)

type deployFlags struct {
	name          string
	provider      string
	awsProfile    string
	org           string
	region        string
	instanceType  string
	hostVolumeGB  int
	manifestPath  string
	localBuild    bool
	controllerImg string
	controllerZip string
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
	f.StringVar(&flags.provider, "provider", "", "Host Provider: fly or aws (default fly)")
	f.StringVar(&flags.awsProfile, "aws-profile", "", "AWS profile name (defaults to saved profile, hosted-orca if present, or AWS default chain)")
	f.StringVar(&flags.org, "org", "", "Fly organization slug (default personal)")
	f.StringVar(&flags.region, "region", "", "Provider region (Fly: sin or bom; AWS: e.g. ap-south-1, us-east-1)")
	f.StringVar(&flags.instanceType, "instance-type", "", "AWS EC2 x86_64 instance type (default t3.medium)")
	f.IntVar(&flags.hostVolumeGB, "host-volume-gb", 0, "Orca Host persistent volume size in GB (default 5 on Fly, 20 on AWS)")
	f.StringVar(&flags.manifestPath, "manifest", "", "Path to Host Manifest (defaults to ./host.yaml if present)")
	f.BoolVar(&flags.localBuild, "local-build", false, "Build controller/ and host/ from local repo instead of pre-built images")
	f.StringVar(&flags.controllerImg, "controller-image", "", "Pre-built Lifecycle Controller container image")
	f.StringVar(&flags.controllerZip, "controller-zip", "", "Pre-built AWS Lambda controller zip package")
	f.StringVar(&flags.hostImg, "host-image", "", "Pre-built base Orca Host container image")
	f.StringVar(&flags.repoRoot, "repo-root", "", "Path to Hosted Orca repository root (for local builds)")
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
	inst, err := resolveOrCreateInstallation(cfg, flags, manifestCandidate, deps.homeDir, deps.getenv)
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

	if inst.EffectiveProvider() == "aws" {
		return runAWSDeploy(cmd, cfgPath, cfg, inst, hostManifest, hostSecrets, flags, deps)
	}
	return runFlyDeploy(cmd, cfgPath, cfg, inst, hostManifest, hostSecrets, flags, deps)
}

func runFlyDeploy(
	cmd *cobra.Command,
	cfgPath string,
	cfg userconfig.Config,
	inst userconfig.Installation,
	hostManifest *manifest.Manifest,
	hostSecrets map[string]string,
	flags deployFlags,
	deps cliDeps,
) error {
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

	inst.Provider = "fly"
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

func runAWSDeploy(
	cmd *cobra.Command,
	cfgPath string,
	cfg userconfig.Config,
	inst userconfig.Installation,
	hostManifest *manifest.Manifest,
	hostSecrets map[string]string,
	flags deployFlags,
	deps cliDeps,
) error {
	ctx := cmd.Context()
	out := cmd.OutOrStdout()
	awsClients, report, preflightErr := checkAWSDeployPreflight(ctx, inst.Region, inst.AWSProfile, deps)
	if preflightErr != nil {
		switch {
		case errors.Is(preflightErr, awsinstaller.ErrNoCredentials):
			if !checkIsTTY(cmd.InOrStdin(), out, deps) {
				return fmt.Errorf("%w for profile %s; run `orca-host aws setup` (or set AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY)",
					preflightErr, displayProfileName(inst.AWSProfile))
			}
			prompter := selectPrompter(cmd.InOrStdin(), out)
			setupNow, confirmErr := prompter.Confirm(
				fmt.Sprintf("No AWS credentials found for profile %s. Set up AWS access now?", displayProfileName(inst.AWSProfile)),
				"",
				true,
			)
			if confirmErr != nil {
				return confirmErr
			}
			if !setupNow {
				return fmt.Errorf("%w; run `orca-host aws setup` to configure credentials", preflightErr)
			}
			setupProfile, setupErr := runAWSSetupFlowWithPrompter(ctx, awsSetupOptions{
				Profile: firstNonEmpty(inst.AWSProfile, awsinstaller.DefaultProfileName),
				Region:  inst.Region,
			}, deps, prompter, true, out)
			if setupErr != nil {
				return setupErr
			}
			inst.AWSProfile = setupProfile
			var rebuildErr error
			awsClients, rebuildErr = buildAWSClients(ctx, inst.Region, inst.AWSProfile, deps)
			if rebuildErr != nil {
				return rebuildErr
			}
		case errors.Is(preflightErr, awsinstaller.ErrMissingPermissions):
			printPreflightMissing(cmd.ErrOrStderr(), report)
			return fmt.Errorf("%w (run `orca-host aws check --profile %s --region %s` or `orca-host aws policy --region %s`)",
				preflightErr, firstNonEmpty(inst.AWSProfile, awsinstaller.DefaultProfileName), inst.Region, inst.Region)
		default:
			return preflightErr
		}
	} else {
		for _, warn := range report.Warnings {
			fmt.Fprintf(out, "Warning: %s\n", warn)
		}
	}

	cwd := resolveWorkDir(deps)
	repoRoot := detectRepoRoot(flags.repoRoot, cwd)
	hostImage := firstNonEmpty(flags.hostImg, deps.getenv("ORCA_HOST_IMAGE"), awsinstaller.DefaultHostImage)

	var inReader *bufio.Reader
	if cmd.InOrStdin() != nil {
		inReader = bufio.NewReader(cmd.InOrStdin())
	}

	result, err := awsinstaller.Run(ctx, awsinstaller.Dependencies{
		Clients: awsClients,
		Runner:  deps.runner,
		In:      inReader,
		Out:     cmd.OutOrStdout(),
	}, awsinstaller.Options{
		InstallationName:  inst.Name,
		Region:            inst.Region,
		InstanceType:      inst.AWSInstanceType,
		HostVolumeSizeGB:  inst.HostVolumeSizeGB,
		ExistingHostID:    inst.HostID,
		RepoRoot:          repoRoot,
		HostImage:         hostImage,
		ControllerZipPath: firstNonEmpty(flags.controllerZip, deps.getenv("ORCA_CONTROLLER_ZIP")),
		GitHubPAT:         flags.githubPAT,
		HostSecrets:       hostSecrets,
		SkipHostBootstrap: flags.skipBootstrap,
		Manifest:          hostManifest,
	})
	if err != nil {
		return err
	}

	inst.Provider = "aws"
	inst.ControllerApp = result.ControllerApp
	inst.ControllerURL = result.ControllerURL
	inst.HostApp = result.HostApp
	inst.Region = result.Region
	inst.HostID = result.HostID
	inst.HostVolumeID = result.HostVolumeID
	inst.AWSAccountID = result.AccountID
	inst.AWSLambdaFunction = result.ControllerApp
	inst.AWSDynamoTable = result.DynamoTable
	inst.AWSLaunchTemplateID = result.LaunchTemplateID
	inst.AWSSecurityGroupID = result.SecurityGroupID
	inst.AWSInstanceType = result.InstanceType
	inst.AWSControllerRole = result.ControllerRole
	inst.AWSHostRole = result.HostRole
	inst.AWSHostProfile = result.HostProfile

	cfg.Put(inst)
	if err := userconfig.Save(cfgPath, cfg); err != nil {
		return err
	}

	fmt.Fprintln(out, "Setup complete.")
	fmt.Fprintf(out, "Installation:         %s (saved in %s)\n", inst.Name, cfgPath)
	fmt.Fprintf(out, "Lifecycle Controller: %s (%s)\n", result.ControllerApp, result.ControllerURL)
	fmt.Fprintf(out, "Orca Host:            %s (instance %s, volume %s)\n", result.HostApp, result.HostID, result.HostVolumeID)
	return nil
}

func checkAWSDeployPreflight(ctx context.Context, region, profile string, deps cliDeps) (awsinstaller.Clients, awsinstaller.PreflightReport, error) {
	clients, err := buildAWSClients(ctx, region, profile, deps)
	if err != nil {
		return awsinstaller.Clients{}, awsinstaller.PreflightReport{}, err
	}
	report, checkErr := awsinstaller.CheckPermissions(ctx, clients, region)
	return clients, report, checkErr
}

func resolveOrCreateInstallation(
	cfg userconfig.Config,
	flags deployFlags,
	manifestCandidate string,
	homeDir string,
	getenv func(string) string,
) (userconfig.Installation, error) {
	inst, isExisting := resolveTargetForDeploy(cfg, flags.name, manifestCandidate)

	requestedProvider := strings.ToLower(strings.TrimSpace(flags.provider))
	if requestedProvider != "" && requestedProvider != "fly" && requestedProvider != "aws" {
		return userconfig.Installation{}, fmt.Errorf("unsupported Host Provider %q (supported: fly, aws)", flags.provider)
	}

	provider := "fly"
	if isExisting {
		provider = inst.EffectiveProvider()
		if requestedProvider != "" && requestedProvider != provider {
			return userconfig.Installation{}, fmt.Errorf("cannot change Host Provider of Installation %q from %s to %s", inst.Name, provider, requestedProvider)
		}
	} else if requestedProvider != "" {
		provider = requestedProvider
	}

	if !isExisting {
		name := strings.TrimSpace(flags.name)
		if name == "" {
			var err error
			name, err = userconfig.GenerateName()
			if err != nil {
				return userconfig.Installation{}, err
			}
		}
		ctrlApp, hostApp := userconfig.DeriveAppNames(name)
		inst = userconfig.Installation{
			Name:          name,
			Provider:      provider,
			ControllerApp: ctrlApp,
			HostApp:       hostApp,
		}
		if provider == "aws" {
			inst.Region = firstNonEmpty(flags.region, getenv("AWS_REGION"), awsinstaller.DefaultRegion)
			inst.HostVolumeSizeGB = awsinstaller.DefaultHostVolumeGB
			inst.AWSInstanceType = awsinstaller.DefaultInstanceType
		} else {
			inst.OrgSlug = "personal"
			inst.Region = config.DefaultRegion
			inst.HostVolumeSizeGB = 5
		}
	}

	if trimmed := strings.TrimSpace(flags.region); trimmed != "" {
		inst.Region = trimmed
	}

	if provider == "aws" {
		validatedRegion, err := awsinstaller.ValidateRegion(inst.Region)
		if err != nil {
			return userconfig.Installation{}, err
		}
		inst.Region = validatedRegion

		if trimmed := strings.TrimSpace(flags.instanceType); trimmed != "" {
			inst.AWSInstanceType = trimmed
		}
		validatedType, err := awsinstaller.ValidateInstanceType(inst.AWSInstanceType)
		if err != nil {
			return userconfig.Installation{}, err
		}
		inst.AWSInstanceType = validatedType

		if flags.hostVolumeGB > 0 {
			inst.HostVolumeSizeGB = flags.hostVolumeGB
		}
		if inst.HostVolumeSizeGB <= 0 {
			return userconfig.Installation{}, errors.New("Orca Host EBS volume size must be greater than 0 GB")
		}
		inst.AWSProfile = awsinstaller.ResolveDefaultAWSProfile(flags.awsProfile, inst.AWSProfile, homeDir, getenv)
		return inst, nil
	}

	if trimmed := strings.TrimSpace(flags.org); trimmed != "" {
		inst.OrgSlug = trimmed
	}
	validatedRegion, err := config.ValidateRegion(inst.Region)
	if err != nil {
		return userconfig.Installation{}, err
	}
	inst.Region = validatedRegion

	if flags.hostVolumeGB > 0 {
		inst.HostVolumeSizeGB = flags.hostVolumeGB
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
