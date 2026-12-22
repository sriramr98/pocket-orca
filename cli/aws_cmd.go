package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hosted-orca/cli/awsinstaller"
	"github.com/spf13/cobra"
)

type awsSetupOptions struct {
	Profile         string
	Region          string
	Method          string
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
	AdminProfile    string
	TemplateOut     string
}

func newAWSCmd(deps cliDeps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "aws",
		Short: "Configure AWS credentials and verify IAM permissions",
	}

	cmd.AddCommand(
		newAWSSetupCmd(deps),
		newAWSCheckCmd(deps),
		newAWSPolicyCmd(),
		newAWSTemplateCmd(deps),
	)
	return cmd
}

func newAWSPolicyCmd() *cobra.Command {
	var (
		region    string
		accountID string
		outPath   string
	)

	cmd := &cobra.Command{
		Use:   "policy",
		Short: "Print the minimal IAM policy JSON needed to deploy Hosted Orca on AWS",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			policyJSON, err := awsinstaller.RenderDeployerPolicyJSON(region, accountID)
			if err != nil {
				return err
			}
			if trimmed := strings.TrimSpace(outPath); trimmed != "" {
				if err := writeTextOutputFile(trimmed, policyJSON); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Wrote minimal IAM deployer policy to %s\n", trimmed)
				return nil
			}
			fmt.Fprint(cmd.OutOrStdout(), policyJSON)
			return nil
		},
	}

	f := cmd.Flags()
	f.StringVar(&region, "region", "", "AWS region for scoped resource ARNs (defaults to * when omitted)")
	f.StringVar(&accountID, "account-id", "", "12-digit AWS account ID for scoped resource ARNs (defaults to * when omitted)")
	f.StringVar(&outPath, "out", "", "Write IAM policy JSON to a file instead of stdout")
	return cmd
}

func newAWSTemplateCmd(deps cliDeps) *cobra.Command {
	var (
		region  string
		outPath string
		s3URL   string
	)

	cmd := &cobra.Command{
		Use:   "template",
		Short: "Print or save the CloudFormation template that creates a deployer IAM user",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			yamlDoc := awsinstaller.RenderCloudFormationTemplateYAML()
			if trimmed := strings.TrimSpace(outPath); trimmed != "" {
				if err := writeTextOutputFile(trimmed, yamlDoc); err != nil {
					return err
				}
				effectiveRegion := resolveAWSRegionFlag(region, deps.getenv)
				out := cmd.OutOrStdout()
				fmt.Fprintf(out, "Wrote CloudFormation template to %s\n\n", trimmed)
				printCloudFormationGuide(out, trimmed, effectiveRegion, s3URL)
				return nil
			}
			fmt.Fprint(cmd.OutOrStdout(), yamlDoc)
			return nil
		},
	}

	f := cmd.Flags()
	f.StringVar(&region, "region", awsinstaller.DefaultRegion, "AWS region for the CloudFormation Console link")
	f.StringVar(&outPath, "out", "", "Write CloudFormation YAML template to a file instead of stdout")
	f.StringVar(&s3URL, "s3-url", "", "Optional public S3 HTTPS URL of this template for a direct CloudFormation quick-create link")
	return cmd
}

func newAWSCheckCmd(deps cliDeps) *cobra.Command {
	var (
		profile string
		region  string
	)

	cmd := &cobra.Command{
		Use:   "check",
		Short: "Verify active AWS credentials and required Hosted Orca IAM permissions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			effectiveRegion := resolveAWSRegionFlag(region, deps.getenv)
			effectiveProfile := awsinstaller.ResolveDefaultAWSProfile(profile, "", deps.homeDir, deps.getenv)
			out := cmd.OutOrStdout()

			clients, err := buildAWSClients(cmd.Context(), effectiveRegion, effectiveProfile, deps)
			if err != nil {
				if errors.Is(err, awsinstaller.ErrNoCredentials) {
					fmt.Fprintf(out, "No AWS credentials found for profile %s.\n", displayProfileName(effectiveProfile))
					fmt.Fprintln(out, "Run `orca-host aws setup` to create or save credentials.")
				}
				return err
			}

			report, checkErr := awsinstaller.CheckPermissions(cmd.Context(), clients, effectiveRegion)
			if checkErr != nil && (errors.Is(checkErr, awsinstaller.ErrNoCredentials) || errors.Is(checkErr, awsinstaller.ErrInvalidCredentials)) {
				if errors.Is(checkErr, awsinstaller.ErrNoCredentials) {
					fmt.Fprintf(out, "No AWS credentials found for profile %s.\n", displayProfileName(effectiveProfile))
				} else {
					fmt.Fprintf(out, "AWS rejected credentials for profile %s.\n", displayProfileName(effectiveProfile))
				}
				fmt.Fprintln(out, "Run `orca-host aws setup` to configure valid AWS access keys.")
				return checkErr
			}

			printPreflightSummary(out, effectiveProfile, report)
			if checkErr != nil {
				if len(report.Missing) > 0 {
					printPreflightMissing(out, report)
					fmt.Fprintf(out, "\nRun `orca-host aws policy --region %s` or `orca-host aws setup --profile %s` to grant missing permissions.\n",
						report.Region, firstNonEmpty(effectiveProfile, awsinstaller.DefaultProfileName))
				}
				return checkErr
			}

			fmt.Fprintln(out, "Status: AWS credentials and IAM permissions are ready for Hosted Orca.")
			return nil
		},
	}

	f := cmd.Flags()
	f.StringVar(&profile, "profile", "", "AWS profile name to check (defaults to hosted-orca if present, else AWS default chain)")
	f.StringVar(&region, "region", "", "AWS region to simulate permissions against (defaults to AWS_REGION or ap-south-1)")
	return cmd
}

func newAWSSetupCmd(deps cliDeps) *cobra.Command {
	var opts awsSetupOptions

	cmd := &cobra.Command{
		Use:   "setup",
		Short: "Guided setup for Hosted Orca AWS credentials and IAM permissions",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := runAWSSetupFlow(cmd.Context(), opts, deps, cmd.InOrStdin(), cmd.OutOrStdout())
			return err
		},
	}

	f := cmd.Flags()
	f.StringVar(&opts.Profile, "profile", awsinstaller.DefaultProfileName, "AWS profile name to create or update")
	f.StringVar(&opts.Region, "region", "", "Default AWS region for the profile (defaults to AWS_REGION or ap-south-1)")
	f.StringVar(&opts.Method, "method", "", "Setup method: cloudformation, manual, provision, or existing")
	f.StringVar(&opts.AccessKeyID, "access-key-id", "", "AWS access key ID (for non-interactive setup)")
	f.StringVar(&opts.SecretAccessKey, "secret-access-key", "", "AWS secret access key (for non-interactive setup)")
	f.StringVar(&opts.SessionToken, "session-token", "", "Optional AWS STS session token")
	f.StringVar(&opts.AdminProfile, "admin-profile", "", "Existing AWS profile with IAM admin access (for --method provision)")
	f.StringVar(&opts.TemplateOut, "template-out", "", "Output path for generated CloudFormation YAML (for --method cloudformation)")
	return cmd
}

func runAWSSetupFlow(
	ctx context.Context,
	opts awsSetupOptions,
	deps cliDeps,
	in io.Reader,
	out io.Writer,
) (string, error) {
	interactiveTTY := checkIsTTY(in, out, deps)
	prompter := selectPrompter(in, out)
	return runAWSSetupFlowWithPrompter(ctx, opts, deps, prompter, interactiveTTY, out)
}

func selectPrompter(in io.Reader, out io.Writer) initPrompter {
	if isInteractiveTTY(in, out) {
		return &huhPrompter{in: in, out: out}
	}
	return newLinePrompter(in, out)
}

func runAWSSetupFlowWithPrompter(
	ctx context.Context,
	opts awsSetupOptions,
	deps cliDeps,
	prompter initPrompter,
	interactiveTTY bool,
	out io.Writer,
) (string, error) {
	targetProfile := strings.TrimSpace(opts.Profile)
	if targetProfile == "" {
		targetProfile = awsinstaller.DefaultProfileName
	}

	effectiveRegion := resolveAWSRegionFlag(opts.Region, deps.getenv)
	validatedRegion, err := awsinstaller.ValidateRegion(effectiveRegion)
	if err != nil {
		return "", err
	}
	effectiveRegion = validatedRegion

	// Non-interactive or direct key path when --access-key-id / --secret-access-key are passed.
	if strings.TrimSpace(opts.AccessKeyID) != "" || strings.TrimSpace(opts.SecretAccessKey) != "" {
		keyID := strings.TrimSpace(opts.AccessKeyID)
		secretKey := strings.TrimSpace(opts.SecretAccessKey)
		if keyID == "" {
			keyID, err = prompter.Input("AWS Access Key ID", "", "AKIA...", "", validateRequiredSingleLine("AWS Access Key ID"))
			if err != nil {
				return "", err
			}
		}
		if secretKey == "" {
			secretKey, err = promptRequiredSecret(prompter, "AWS Secret Access Key", "Paste the secret access key.")
			if err != nil {
				return "", err
			}
		}
		return verifyAndSaveStaticProfile(ctx, targetProfile, effectiveRegion, keyID, secretKey, opts.SessionToken, deps, prompter, interactiveTTY, out)
	}

	credsPath, cfgPath, err := awsinstaller.AWSCredentialsPaths(deps.homeDir, deps.getenv)
	if err != nil {
		return "", err
	}
	localProfiles, _ := awsinstaller.ListLocalAWSProfiles(credsPath, cfgPath)

	method := strings.ToLower(strings.TrimSpace(opts.Method))
	if method == "" && strings.TrimSpace(opts.AdminProfile) != "" {
		method = "provision"
	}
	if method == "" {
		method, err = promptSetupMethod(prompter, localProfiles, hasEnvAWSCredentials(deps.getenv))
		if err != nil {
			return "", err
		}
	}

	switch method {
	case "cloudformation":
		return runCloudFormationSetup(ctx, targetProfile, effectiveRegion, opts.TemplateOut, deps, prompter, interactiveTTY, out)
	case "manual":
		return runManualKeySetup(ctx, targetProfile, effectiveRegion, deps, prompter, interactiveTTY, out)
	case "provision":
		return runProvisionSetup(ctx, targetProfile, effectiveRegion, opts.AdminProfile, localProfiles, deps, prompter, out)
	case "existing":
		return runExistingCheckSetup(ctx, opts.Profile, effectiveRegion, localProfiles, deps, prompter, out)
	default:
		return "", fmt.Errorf("unsupported AWS setup method %q (supported: cloudformation, manual, provision, existing)", method)
	}
}

func promptSetupMethod(prompter initPrompter, localProfiles []string, hasEnvCreds bool) (string, error) {
	cfOpt := promptOption{
		Label: "CloudFormation template in AWS Console (easiest when you have no local AWS keys)",
		Value: "cloudformation",
	}
	provOpt := promptOption{
		Label: "Create a least-privilege IAM deployer user using existing admin AWS credentials",
		Value: "provision",
	}
	manualOpt := promptOption{
		Label: "Paste existing IAM user access keys manually (shows minimal IAM policy guide)",
		Value: "manual",
	}
	existingOpt := promptOption{
		Label: "Check an existing local AWS profile or environment credentials",
		Value: "existing",
	}

	options := []promptOption{cfOpt, provOpt, manualOpt, existingOpt}
	defaultChoice := "cloudformation"
	if len(localProfiles) > 0 || hasEnvCreds {
		options = []promptOption{provOpt, cfOpt, existingOpt, manualOpt}
		defaultChoice = "provision"
	}

	return prompter.Select(
		"How do you want to set up AWS access for Hosted Orca?",
		"Credentials are stored in a dedicated AWS profile without overwriting [default].",
		options,
		defaultChoice,
	)
}

func runCloudFormationSetup(
	ctx context.Context,
	targetProfile string,
	region string,
	templateOut string,
	deps cliDeps,
	prompter initPrompter,
	interactiveTTY bool,
	out io.Writer,
) (string, error) {
	tplPath := strings.TrimSpace(templateOut)
	if tplPath == "" {
		wd := resolveWorkDir(deps)
		if wd != "" {
			tplPath = filepath.Join(wd, "hosted-orca-deployer.yaml")
		} else {
			tplPath = "hosted-orca-deployer.yaml"
		}
	}

	if err := writeTextOutputFile(tplPath, awsinstaller.RenderCloudFormationTemplateYAML()); err != nil {
		return "", err
	}
	fmt.Fprintf(out, "Saved CloudFormation template to %s\n\n", tplPath)
	printCloudFormationGuide(out, tplPath, region, "")
	fmt.Fprintln(out)

	keyID, err := prompter.Input("AccessKeyId", "Paste AccessKeyId from the CloudFormation stack Outputs tab.", "AKIA...", "", validateRequiredSingleLine("AccessKeyId"))
	if err != nil {
		return "", err
	}
	secretKey, err := promptRequiredSecret(prompter, "SecretAccessKey", "Paste SecretAccessKey from the CloudFormation stack Outputs tab.")
	if err != nil {
		return "", err
	}

	return verifyAndSaveStaticProfile(ctx, targetProfile, region, keyID, secretKey, "", deps, prompter, interactiveTTY, out)
}

func runManualKeySetup(
	ctx context.Context,
	targetProfile string,
	region string,
	deps cliDeps,
	prompter initPrompter,
	interactiveTTY bool,
	out io.Writer,
) (string, error) {
	fmt.Fprintln(out, "Create an IAM user in AWS Console (https://console.aws.amazon.com/iam/home#/users) and attach the policy from:")
	fmt.Fprintf(out, "  orca-host aws policy --region %s\n\n", region)

	keyID, err := prompter.Input("AWS Access Key ID", "", "AKIA...", "", validateRequiredSingleLine("AWS Access Key ID"))
	if err != nil {
		return "", err
	}
	secretKey, err := promptRequiredSecret(prompter, "AWS Secret Access Key", "Enter the secret access key for this IAM user.")
	if err != nil {
		return "", err
	}
	sessionToken, err := prompter.Input("AWS Session Token (optional, leave empty for permanent IAM user keys)", "", "", "", nil)
	if err != nil {
		return "", err
	}

	return verifyAndSaveStaticProfile(ctx, targetProfile, region, keyID, secretKey, sessionToken, deps, prompter, interactiveTTY, out)
}

func runProvisionSetup(
	ctx context.Context,
	targetProfile string,
	region string,
	adminProfileFlag string,
	localProfiles []string,
	deps cliDeps,
	prompter initPrompter,
	out io.Writer,
) (string, error) {
	adminProfile := strings.TrimSpace(adminProfileFlag)
	if adminProfile == "" && len(localProfiles) > 0 {
		options := make([]promptOption, 0, len(localProfiles)+1)
		defaultChoice := ""
		for _, p := range localProfiles {
			options = append(options, promptOption{Label: p, Value: p})
			if defaultChoice == "" && p != targetProfile {
				defaultChoice = p
			}
		}
		if defaultChoice == "" {
			defaultChoice = localProfiles[0]
		}
		options = append(options, promptOption{Label: "Environment / default AWS credential chain", Value: "__env__"})

		selected, err := prompter.Select(
			"Select existing AWS admin profile to create the deployer IAM user:",
			"Your admin profile is only used once to create/update the least-privilege IAM user.",
			options,
			defaultChoice,
		)
		if err != nil {
			return "", err
		}
		if selected != "__env__" {
			adminProfile = selected
		}
	}

	adminClients, err := buildAWSClients(ctx, region, adminProfile, deps)
	if err != nil {
		return "", fmt.Errorf("load admin AWS profile %s: %w", displayProfileName(adminProfile), err)
	}

	fmt.Fprintf(out, "Creating least-privilege IAM user %s and policy %s using profile %s...\n",
		awsinstaller.DefaultDeployerUserName, awsinstaller.DefaultDeployerPolicyName, displayProfileName(adminProfile))

	res, err := awsinstaller.ProvisionDeployerUser(ctx, adminClients, awsinstaller.ProvisionDeployerOptions{
		Region: region,
	})
	if err != nil {
		return "", err
	}

	saved, err := awsinstaller.WriteAWSProfile(awsinstaller.WriteAWSProfileOptions{
		HomeDir:         deps.homeDir,
		Getenv:          deps.getenv,
		Profile:         targetProfile,
		Region:          region,
		AccessKeyID:     res.AccessKeyID,
		SecretAccessKey: res.SecretAccessKey,
	})
	if err != nil {
		return "", err
	}

	actionWord := "Created"
	if res.PolicyUpdated {
		actionWord = "Updated"
	}
	fmt.Fprintf(out, "Account:        %s\n", res.AccountID)
	fmt.Fprintf(out, "IAM User:       %s (%s)\n", res.UserName, res.UserARN)
	fmt.Fprintf(out, "IAM Policy:     %s (%s, %s)\n", res.PolicyName, res.PolicyARN, actionWord)
	fmt.Fprintf(out, "Saved profile:  %s (%s)\n", saved.Profile, saved.CredentialsPath)

	// Newly created IAM access keys can take a few seconds to become active in real AWS.
	maxAttempts := 1
	if deps.newAWSStaticClients == nil {
		maxAttempts = 5
	}
	for attempt := 0; attempt < maxAttempts; attempt++ {
		verifyClients, err := buildAWSStaticClients(ctx, region, res.AccessKeyID, res.SecretAccessKey, "", deps)
		if err != nil {
			return "", err
		}
		report, checkErr := awsinstaller.CheckPermissions(ctx, verifyClients, region)
		if checkErr == nil {
			for _, w := range report.Warnings {
				fmt.Fprintf(out, "Warning: %s\n", w)
			}
			fmt.Fprintf(out, "Verified permissions (%s mode). Ready to run `orca-host deploy --provider aws`.\n", report.Mode)
			return saved.Profile, nil
		}
		if errors.Is(checkErr, awsinstaller.ErrInvalidCredentials) && attempt+1 < maxAttempts {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(2 * time.Second):
			}
			continue
		}
		if errors.Is(checkErr, awsinstaller.ErrInvalidCredentials) {
			fmt.Fprintln(out, "Note: AWS IAM access key propagation is still in progress; run `orca-host aws check` in a few seconds.")
			return saved.Profile, nil
		}
		return "", checkErr
	}
	return saved.Profile, nil
}

func runExistingCheckSetup(
	ctx context.Context,
	requestedProfile string,
	region string,
	localProfiles []string,
	deps cliDeps,
	prompter initPrompter,
	out io.Writer,
) (string, error) {
	chosen := strings.TrimSpace(requestedProfile)
	if chosen == "" && len(localProfiles) > 0 {
		options := make([]promptOption, 0, len(localProfiles)+1)
		for _, p := range localProfiles {
			options = append(options, promptOption{Label: p, Value: p})
		}
		options = append(options, promptOption{Label: "Environment / default AWS credential chain", Value: "__env__"})
		selected, err := prompter.Select(
			"Select existing AWS profile to verify:",
			"",
			options,
			localProfiles[0],
		)
		if err != nil {
			return "", err
		}
		if selected != "__env__" {
			chosen = selected
		}
	}

	effectiveProfile := awsinstaller.ResolveDefaultAWSProfile(chosen, "", deps.homeDir, deps.getenv)
	clients, err := buildAWSClients(ctx, region, effectiveProfile, deps)
	if err != nil {
		return "", err
	}
	report, checkErr := awsinstaller.CheckPermissions(ctx, clients, region)
	printPreflightSummary(out, effectiveProfile, report)
	if checkErr != nil {
		if len(report.Missing) > 0 {
			printPreflightMissing(out, report)
		}
		return "", checkErr
	}
	fmt.Fprintf(out, "Profile %s is ready for Hosted Orca.\n", displayProfileName(effectiveProfile))
	return effectiveProfile, nil
}

func verifyAndSaveStaticProfile(
	ctx context.Context,
	targetProfile string,
	region string,
	keyID string,
	secretKey string,
	sessionToken string,
	deps cliDeps,
	prompter initPrompter,
	interactiveTTY bool,
	out io.Writer,
) (string, error) {
	clients, err := buildAWSStaticClients(ctx, region, keyID, secretKey, sessionToken, deps)
	if err != nil {
		return "", err
	}

	fmt.Fprintln(out, "Verifying AWS credentials and IAM permissions...")
	report, checkErr := awsinstaller.CheckPermissions(ctx, clients, region)
	if checkErr != nil {
		if errors.Is(checkErr, awsinstaller.ErrNoCredentials) || errors.Is(checkErr, awsinstaller.ErrInvalidCredentials) {
			return "", checkErr
		}
		if errors.Is(checkErr, awsinstaller.ErrMissingPermissions) {
			printPreflightSummary(out, targetProfile, report)
			printPreflightMissing(out, report)
			if !interactiveTTY {
				return "", checkErr
			}
			saveAnyway, confirmErr := prompter.Confirm("Credentials authenticated, but required permissions are missing. Save profile anyway?", "", false)
			if confirmErr != nil {
				return "", confirmErr
			}
			if !saveAnyway {
				return "", checkErr
			}
		} else {
			return "", checkErr
		}
	}

	saved, err := awsinstaller.WriteAWSProfile(awsinstaller.WriteAWSProfileOptions{
		HomeDir:         deps.homeDir,
		Getenv:          deps.getenv,
		Profile:         targetProfile,
		Region:          region,
		AccessKeyID:     keyID,
		SecretAccessKey: secretKey,
		SessionToken:    sessionToken,
	})
	if err != nil {
		return "", err
	}

	fmt.Fprintf(out, "Account:        %s (%s)\n", report.Identity.AccountID, report.Identity.ARN)
	fmt.Fprintf(out, "Saved profile:  %s (%s)\n", saved.Profile, saved.CredentialsPath)
	fmt.Fprintf(out, "Config file:    %s (region = %s)\n", saved.ConfigPath, region)
	for _, w := range report.Warnings {
		fmt.Fprintf(out, "Warning: %s\n", w)
	}
	if checkErr == nil {
		fmt.Fprintf(out, "Ready to run `orca-host deploy --provider aws`.\n")
	}
	return saved.Profile, nil
}

func promptRequiredSecret(prompter initPrompter, title, description string) (string, error) {
	val, err := prompter.SecretInput(title, description, "")
	if err != nil {
		return "", err
	}
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return "", fmt.Errorf("%s cannot be empty", title)
	}
	if strings.ContainsAny(trimmed, "\r\n") {
		return "", fmt.Errorf("%s cannot contain newline characters", title)
	}
	return trimmed, nil
}

func validateRequiredSingleLine(label string) func(string) error {
	return func(s string) error {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return fmt.Errorf("%s is required", label)
		}
		if strings.ContainsAny(trimmed, "\r\n") {
			return fmt.Errorf("%s cannot contain newline characters", label)
		}
		return nil
	}
}

func writeTextOutputFile(path, content string) error {
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create output directory %s: %w", dir, err)
		}
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func printCloudFormationGuide(w io.Writer, templatePath, region, s3URL string) {
	consoleURL := awsinstaller.CloudFormationConsoleURL(region, s3URL)
	fmt.Fprintf(w, "Open AWS CloudFormation Console:\n  %s\n\n", consoleURL)
	if strings.TrimSpace(s3URL) == "" {
		fmt.Fprintln(w, "Steps in AWS Console:")
		fmt.Fprintln(w, "  1. Select \"Template is ready\" and \"Upload a template file\".")
		fmt.Fprintf(w, "  2. Upload: %s\n", templatePath)
		fmt.Fprintf(w, "  3. Enter stack name \"%s\" and click Next.\n", awsinstaller.DefaultCloudFormationStackName)
		fmt.Fprintln(w, "  4. Check \"I acknowledge that AWS CloudFormation might create IAM resources with custom names\" and submit.")
		fmt.Fprintln(w, "  5. Once status is CREATE_COMPLETE, open the Outputs tab and copy AccessKeyId and SecretAccessKey.")
		return
	}
	fmt.Fprintln(w, "Steps in AWS Console:")
	fmt.Fprintln(w, "  1. Review the stack parameters in the quick-create form.")
	fmt.Fprintln(w, "  2. Check \"I acknowledge that AWS CloudFormation might create IAM resources with custom names\" and click Create stack.")
	fmt.Fprintln(w, "  3. Once status is CREATE_COMPLETE, open the Outputs tab and copy AccessKeyId and SecretAccessKey.")
}

func printPreflightSummary(w io.Writer, profile string, report awsinstaller.PreflightReport) {
	if report.Identity.AccountID != "" {
		fmt.Fprintf(w, "AWS Account:  %s\n", report.Identity.AccountID)
	}
	if report.Identity.ARN != "" {
		fmt.Fprintf(w, "AWS Identity: %s\n", report.Identity.ARN)
	}
	fmt.Fprintf(w, "Profile:      %s\n", displayProfileName(profile))
	fmt.Fprintf(w, "Region:       %s\n", report.Region)
	if report.Mode != "" {
		fmt.Fprintf(w, "Check mode:   %s\n", report.Mode)
	}
	for _, warn := range report.Warnings {
		fmt.Fprintf(w, "Warning: %s\n", warn)
	}
}

func printPreflightMissing(w io.Writer, report awsinstaller.PreflightReport) {
	if len(report.Missing) == 0 {
		return
	}
	fmt.Fprintln(w, "\nMissing required AWS IAM permissions:")
	lastGroup := ""
	for _, item := range report.Missing {
		if item.Group != lastGroup {
			fmt.Fprintf(w, "  %s:\n", item.Group)
			lastGroup = item.Group
		}
		fmt.Fprintf(w, "    - %s (%s)\n", item.Action, item.Reason)
	}
}

func resolveAWSRegionFlag(flagVal string, getenv func(string) string) string {
	var envRegion string
	if getenv != nil {
		envRegion = getenv("AWS_REGION")
		if strings.TrimSpace(envRegion) == "" {
			envRegion = getenv("AWS_DEFAULT_REGION")
		}
	}
	return firstNonEmpty(flagVal, envRegion, awsinstaller.DefaultRegion)
}

func hasEnvAWSCredentials(getenv func(string) string) bool {
	if getenv == nil {
		return false
	}
	return strings.TrimSpace(getenv("AWS_ACCESS_KEY_ID")) != "" &&
		strings.TrimSpace(getenv("AWS_SECRET_ACCESS_KEY")) != ""
}

func displayProfileName(profile string) string {
	if strings.TrimSpace(profile) == "" {
		return "(default AWS credential chain)"
	}
	return profile
}
