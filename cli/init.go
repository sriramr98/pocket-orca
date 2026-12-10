package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hosted-orca/cli/installer"
	"github.com/hosted-orca/cli/userconfig"
	"github.com/spf13/cobra"
)

func newInitCmd(deps cliDeps) *cobra.Command {
	var (
		manifestPath string
		force        bool
		yes          bool
	)

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Create a Host Manifest (host.yaml) interactively",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runInitCmd(cmd, manifestPath, force, yes, deps)
		},
	}

	cmd.Flags().StringVar(&manifestPath, "manifest", "host.yaml", "Path to write the Host Manifest")
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Overwrite an existing Host Manifest")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip prompts and write default settings")
	return cmd
}

func runInitCmd(cmd *cobra.Command, manifestPath string, force, yes bool, deps cliDeps) error {
	target := strings.TrimSpace(manifestPath)
	if target == "" {
		target = "host.yaml"
	}

	in := cmd.InOrStdin()
	out := cmd.OutOrStdout()
	var prompter initPrompter
	if !yes {
		if isInteractiveTTY(in, out) {
			prompter = &huhPrompter{in: in, out: out}
		} else {
			prompter = newLinePrompter(in, out)
		}
	}

	if _, err := os.Stat(target); err == nil && !force {
		if yes {
			fmt.Fprintf(out, "%s already exists; keeping existing file. Pass --force to overwrite.\n", target)
			return nil
		}
		overwrite, err := prompter.Confirm(fmt.Sprintf("%s already exists. Overwrite it?", target), "", false)
		if err != nil {
			return err
		}
		if !overwrite {
			fmt.Fprintf(out, "Kept existing %s.\n", target)
			return nil
		}
	}

	defaults := detectLocalGitIdentity(cmd.Context(), deps.runner)
	var res initResult
	if yes {
		res = defaultInitResult(defaults)
	} else {
		var err error
		res, err = runInitWizard(prompter, defaults)
		if err != nil {
			return err
		}
	}

	for _, s := range res.Secrets {
		displayPath := userconfig.SecretDisplayPath(s.Filename)
		if err := userconfig.WriteSecretFile(displayPath, s.Value, deps.homeDir); err != nil {
			return err
		}
		fmt.Fprintf(out, "Saved secret %s to %s (mode 0600).\n", s.Name, displayPath)
	}

	rendered, err := renderHostManifestYAML(res)
	if err != nil {
		return err
	}

	if dir := filepath.Dir(target); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create directory %s: %w", dir, err)
		}
	}
	if err := os.WriteFile(target, []byte(rendered), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", target, err)
	}

	fmt.Fprintf(out, "Created %s.\n", target)
	fmt.Fprintf(out, "Add languages or SDKs to %s anytime, then run `orca-host deploy`.\n", target)
	return nil
}

func detectLocalGitIdentity(ctx context.Context, runner installer.CommandRunner) initDefaults {
	if runner == nil {
		return initDefaults{}
	}
	nameOut, _, nameErr := runner.Run(ctx, installer.CommandSpec{
		Name: "git",
		Args: []string{"config", "--get", "user.name"},
	})
	emailOut, _, emailErr := runner.Run(ctx, installer.CommandSpec{
		Name: "git",
		Args: []string{"config", "--get", "user.email"},
	})
	var defaults initDefaults
	if nameErr == nil {
		defaults.GitName = strings.TrimSpace(nameOut)
	}
	if emailErr == nil {
		defaults.GitEmail = strings.TrimSpace(emailOut)
	}
	return defaults
}
