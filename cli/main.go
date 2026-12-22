// Command orca-host is the Host CLI for creating and managing Hosted Orca Installations on Fly.io.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/hosted-orca/cli/awsinstaller"
	"github.com/hosted-orca/cli/installer"
	"github.com/hosted-orca/cli/userconfig"
	"github.com/spf13/cobra"
)

// version is overridden at build time with -ldflags "-X main.version=...".
var version = "dev"

type cliDeps struct {
	getenv              func(string) string
	stdin               io.Reader
	stdout              io.Writer
	stderr              io.Writer
	runner              installer.CommandRunner
	newFlyClient        func(token string) installer.FlyClient
	newAWSClients       func(ctx context.Context, region, profile string) (awsinstaller.Clients, error)
	newAWSStaticClients func(ctx context.Context, region, accessKeyID, secretAccessKey, sessionToken string) (awsinstaller.Clients, error)
	isTTY               func(io.Reader, io.Writer) bool
	configPath          string
	homeDir             string
	workDir             string
}

func main() {
	if err := runCLI(context.Background(), os.Args[1:], cliDeps{
		getenv: os.Getenv,
		stdin:  os.Stdin,
		stdout: os.Stdout,
		stderr: os.Stderr,
		runner: installer.ExecRunner{},
	}); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func runCLI(ctx context.Context, args []string, deps cliDeps) error {
	root := newRootCmd(deps)
	root.SetArgs(args)
	if deps.stdin != nil {
		root.SetIn(deps.stdin)
	}
	if deps.stdout != nil {
		root.SetOut(deps.stdout)
	}
	if deps.stderr != nil {
		root.SetErr(deps.stderr)
	}
	return root.ExecuteContext(ctx)
}

func newRootCmd(deps cliDeps) *cobra.Command {
	root := &cobra.Command{
		Use:           "orca-host",
		Short:         "Manage Hosted Orca Installations",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	root.AddCommand(
		newInitCmd(deps),
		newDeployCmd(deps),
		newAWSCmd(deps),
		newPairCmd(deps),
		newStatusCmd(deps),
		newWakeCmd(deps),
		newStopCmd(deps),
		newSSHCmd(deps),
		newDestroyCmd(deps),
		newListCmd(deps),
		newUseCmd(deps),
	)
	return root
}

func loadUserConfig(deps cliDeps) (string, userconfig.Config, error) {
	path := strings.TrimSpace(deps.configPath)
	if path == "" {
		var err error
		path, err = userconfig.DefaultPath()
		if err != nil {
			return "", userconfig.Config{}, err
		}
	}
	cfg, err := userconfig.Load(path)
	return path, cfg, err
}

func resolveWorkDir(deps cliDeps) string {
	if trimmed := strings.TrimSpace(deps.workDir); trimmed != "" {
		return trimmed
	}
	cwd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return cwd
}

func detectLocalManifestPath(deps cliDeps) string {
	wd := resolveWorkDir(deps)
	if wd == "" {
		return ""
	}
	candidate := filepath.Join(wd, "host.yaml")
	if _, err := os.Stat(candidate); err == nil {
		return candidate
	}
	return ""
}

func resolveInstallation(cfg userconfig.Config, name string, deps cliDeps) (userconfig.Installation, error) {
	return cfg.ResolveForManifest(name, detectLocalManifestPath(deps))
}

func completeInstallationNames(deps cliDeps) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		_, cfg, err := loadUserConfig(deps)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var matches []string
		for _, name := range cfg.SortedNames() {
			if strings.HasPrefix(name, toComplete) {
				matches = append(matches, name)
			}
		}
		return matches, cobra.ShellCompDirectiveNoFileComp
	}
}

func registerNameFlagCompletion(cmd *cobra.Command, deps cliDeps) {
	_ = cmd.RegisterFlagCompletionFunc("name", completeInstallationNames(deps))
}

func buildAWSClients(ctx context.Context, region, profile string, deps cliDeps) (awsinstaller.Clients, error) {
	var (
		clients awsinstaller.Clients
		err     error
	)
	if deps.newAWSClients != nil {
		clients, err = deps.newAWSClients(ctx, region, profile)
	} else {
		clients, err = awsinstaller.NewAWSClientsWithProfile(ctx, region, profile)
	}
	if err != nil {
		return awsinstaller.Clients{}, awsinstaller.ClassifyCredentialError(err)
	}
	return clients, nil
}

func buildAWSStaticClients(ctx context.Context, region, accessKeyID, secretAccessKey, sessionToken string, deps cliDeps) (awsinstaller.Clients, error) {
	var (
		clients awsinstaller.Clients
		err     error
	)
	if deps.newAWSStaticClients != nil {
		clients, err = deps.newAWSStaticClients(ctx, region, accessKeyID, secretAccessKey, sessionToken)
	} else {
		clients, err = awsinstaller.NewAWSClientsWithStaticCredentials(ctx, region, accessKeyID, secretAccessKey, sessionToken)
	}
	if err != nil {
		return awsinstaller.Clients{}, awsinstaller.ClassifyCredentialError(err)
	}
	return clients, nil
}

func checkIsTTY(in io.Reader, out io.Writer, deps cliDeps) bool {
	if deps.isTTY != nil {
		return deps.isTTY(in, out)
	}
	return isInteractiveTTY(in, out)
}
