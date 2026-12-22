package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/hosted-orca/cli/awsinstaller"
	"github.com/hosted-orca/cli/flyapi"
	"github.com/hosted-orca/cli/installer"
	"github.com/hosted-orca/cli/userconfig"
	"github.com/spf13/cobra"
)

func newPairCmd(deps cliDeps) *cobra.Command {
	var name string

	cmd := &cobra.Command{
		Use:   "pair",
		Short: "Generate a Controller Pairing QR code and link without redeploying",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, cfg, err := loadUserConfig(deps)
			if err != nil {
				return err
			}
			inst, err := resolveInstallation(cfg, name, deps)
			if err != nil {
				return err
			}
			if inst.EffectiveProvider() == "aws" {
				profile := awsinstaller.ResolveDefaultAWSProfile("", inst.AWSProfile, deps.homeDir, deps.getenv)
				clients, err := buildAWSClients(cmd.Context(), inst.Region, profile, deps)
				if err != nil {
					return err
				}
				fn := inst.AWSLambdaFunction
				if fn == "" {
					fn = inst.ControllerApp
				}
				return awsinstaller.RotateControllerPairing(
					cmd.Context(),
					clients.Lambda,
					cmd.OutOrStdout(),
					fn,
					inst.ControllerURL,
				)
			}
			return installer.RotateControllerPairing(
				cmd.Context(),
				deps.runner,
				cmd.OutOrStdout(),
				inst.ControllerApp,
				inst.ControllerURL,
			)
		},
	}

	cmd.Flags().StringVarP(&name, "name", "n", "", "Installation name (defaults to current)")
	registerNameFlagCompletion(cmd, deps)
	return cmd
}

func newStatusCmd(deps cliDeps) *cobra.Command {
	var (
		name     string
		flyToken string
	)

	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the active Installation and Orca Host state",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, cfg, err := loadUserConfig(deps)
			if err != nil {
				return err
			}
			inst, err := resolveInstallation(cfg, name, deps)
			if err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			if inst.EffectiveProvider() == "aws" {
				profile := awsinstaller.ResolveDefaultAWSProfile("", inst.AWSProfile, deps.homeDir, deps.getenv)
				clients, err := buildAWSClients(cmd.Context(), inst.Region, profile, deps)
				if err != nil {
					return err
				}
				state, err := awsinstaller.HostStatus(cmd.Context(), clients.EC2, inst.HostID)
				if err != nil {
					return err
				}
				hostID := inst.HostID
				if hostID == "" {
					hostID = "-"
				}
				volID := inst.HostVolumeID
				if volID == "" {
					volID = "-"
				}
				fmt.Fprintf(out, "Installation:         %s (aws)\n", inst.Name)
				fmt.Fprintf(out, "Lifecycle Controller: %s (%s)\n", inst.ControllerApp, inst.ControllerURL)
				fmt.Fprintf(out, "Orca Host:            %s (instance %s, volume %s, region %s, state %s)\n", inst.HostApp, hostID, volID, inst.Region, state)
				return nil
			}

			flyClient, err := buildFlyClient(cmd.Context(), flyToken, deps)
			if err != nil {
				return err
			}
			machines, err := flyClient.ListMachines(cmd.Context(), inst.HostApp)
			if err != nil {
				return err
			}

			state := "missing"
			machineID := "-"
			if len(machines) > 0 {
				machineID = machines[0].ID
				state = machines[0].State
			}

			fmt.Fprintf(out, "Installation:         %s\n", inst.Name)
			fmt.Fprintf(out, "Lifecycle Controller: %s (%s)\n", inst.ControllerApp, inst.ControllerURL)
			fmt.Fprintf(out, "Orca Host:            %s (machine %s, region %s, state %s)\n", inst.HostApp, machineID, inst.Region, state)
			return nil
		},
	}

	cmd.Flags().StringVarP(&name, "name", "n", "", "Installation name (defaults to current)")
	cmd.Flags().StringVar(&flyToken, "fly-token", "", "Fly API token")
	registerNameFlagCompletion(cmd, deps)
	return cmd
}

func newWakeCmd(deps cliDeps) *cobra.Command {
	var (
		name     string
		flyToken string
	)

	cmd := &cobra.Command{
		Use:   "wake",
		Short: "Wake the Orca Host",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			_, cfg, err := loadUserConfig(deps)
			if err != nil {
				return err
			}
			inst, err := resolveInstallation(cfg, name, deps)
			if err != nil {
				return err
			}
			if inst.EffectiveProvider() == "aws" {
				profile := awsinstaller.ResolveDefaultAWSProfile("", inst.AWSProfile, deps.homeDir, deps.getenv)
				clients, err := buildAWSClients(ctx, inst.Region, profile, deps)
				if err != nil {
					return err
				}
				if err := awsinstaller.WakeHost(ctx, clients.EC2, inst.HostID); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Woke Orca Host %s (%s).\n", inst.HostApp, inst.HostID)
				return nil
			}

			flyClient, err := buildFlyClient(ctx, flyToken, deps)
			if err != nil {
				return err
			}
			machine, err := requirePrimaryHostMachine(ctx, flyClient, inst.HostApp)
			if err != nil {
				return err
			}
			if err := flyClient.StartMachine(ctx, inst.HostApp, machine.ID); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Woke Orca Host %s (%s).\n", inst.HostApp, machine.ID)
			return nil
		},
	}

	cmd.Flags().StringVarP(&name, "name", "n", "", "Installation name (defaults to current)")
	cmd.Flags().StringVar(&flyToken, "fly-token", "", "Fly API token")
	registerNameFlagCompletion(cmd, deps)
	return cmd
}

func newStopCmd(deps cliDeps) *cobra.Command {
	var (
		name     string
		flyToken string
	)

	cmd := &cobra.Command{
		Use:   "stop",
		Short: "Stop the Orca Host",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			_, cfg, err := loadUserConfig(deps)
			if err != nil {
				return err
			}
			inst, err := resolveInstallation(cfg, name, deps)
			if err != nil {
				return err
			}
			if inst.EffectiveProvider() == "aws" {
				profile := awsinstaller.ResolveDefaultAWSProfile("", inst.AWSProfile, deps.homeDir, deps.getenv)
				clients, err := buildAWSClients(ctx, inst.Region, profile, deps)
				if err != nil {
					return err
				}
				if err := awsinstaller.StopHost(ctx, clients.EC2, inst.HostID); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Stopped Orca Host %s (%s).\n", inst.HostApp, inst.HostID)
				return nil
			}

			flyClient, err := buildFlyClient(ctx, flyToken, deps)
			if err != nil {
				return err
			}
			machine, err := requirePrimaryHostMachine(ctx, flyClient, inst.HostApp)
			if err != nil {
				return err
			}
			_, stderr, err := deps.runner.Run(ctx, installer.CommandSpec{
				Name: "fly",
				Args: []string{"machine", "stop", machine.ID, "--app", inst.HostApp},
			})
			if err != nil {
				return fmt.Errorf("stop Orca Host: %w (%s)", err, strings.TrimSpace(stderr))
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Stopped Orca Host %s (%s).\n", inst.HostApp, machine.ID)
			return nil
		},
	}

	cmd.Flags().StringVarP(&name, "name", "n", "", "Installation name (defaults to current)")
	cmd.Flags().StringVar(&flyToken, "fly-token", "", "Fly API token")
	registerNameFlagCompletion(cmd, deps)
	return cmd
}

func newSSHCmd(deps cliDeps) *cobra.Command {
	var name string

	cmd := &cobra.Command{
		Use:   "ssh [command...]",
		Short: "Open an interactive shell or run a command on the Orca Host",
		RunE: func(cmd *cobra.Command, args []string) error {
			_, cfg, err := loadUserConfig(deps)
			if err != nil {
				return err
			}
			inst, err := resolveInstallation(cfg, name, deps)
			if err != nil {
				return err
			}

			if inst.EffectiveProvider() == "aws" {
				profile := awsinstaller.ResolveDefaultAWSProfile("", inst.AWSProfile, deps.homeDir, deps.getenv)
				if len(args) > 0 {
					clients, err := buildAWSClients(cmd.Context(), inst.Region, profile, deps)
					if err != nil {
						return err
					}
					stdout, stderr, exitCode, err := awsinstaller.RunContainerCommand(
						cmd.Context(),
						clients.SSM,
						inst.HostID,
						strings.Join(args, " "),
						500*time.Millisecond,
						2*time.Minute,
					)
					if stdout != "" {
						fmt.Fprint(cmd.OutOrStdout(), stdout)
					}
					if stderr != "" {
						fmt.Fprint(cmd.ErrOrStderr(), stderr)
					}
					if err != nil {
						return fmt.Errorf("run command on %s via SSM: %w", inst.HostApp, err)
					}
					if exitCode != 0 {
						return fmt.Errorf("remote command exited with status %d", exitCode)
					}
					return nil
				}

				ssmArgs := []string{
					"ssm", "start-session",
					"--target", inst.HostID,
					"--region", inst.Region,
					"--document-name", "AWS-StartInteractiveCommand",
					"--parameters", `command="sudo docker exec -it orca-host sh -l"`,
				}
				if profile != "" {
					ssmArgs = append(ssmArgs, "--profile", profile)
				}
				_, stderr, err := deps.runner.Run(cmd.Context(), installer.CommandSpec{
					Name:        "aws",
					Args:        ssmArgs,
					Stdin:       cmd.InOrStdin(),
					Stdout:      cmd.OutOrStdout(),
					Stderr:      cmd.ErrOrStderr(),
					Interactive: true,
				})
				if err != nil {
					return fmt.Errorf("start AWS SSM interactive session on %s (requires `aws` CLI and `session-manager-plugin`): %w (%s)", inst.HostID, err, strings.TrimSpace(stderr))
				}
				return nil
			}

			flyArgs := []string{"ssh", "console", "--app", inst.HostApp}
			if len(args) > 0 {
				flyArgs = append(flyArgs, "-C", strings.Join(args, " "))
			}
			_, stderr, err := deps.runner.Run(cmd.Context(), installer.CommandSpec{
				Name:        "fly",
				Args:        flyArgs,
				Stdin:       cmd.InOrStdin(),
				Stdout:      cmd.OutOrStdout(),
				Stderr:      cmd.ErrOrStderr(),
				Interactive: true,
			})
			if err != nil {
				return fmt.Errorf("ssh to %s: %w (%s)", inst.HostApp, err, strings.TrimSpace(stderr))
			}
			return nil
		},
	}

	// Pass flags inside remote commands (e.g. `orca-host ssh ls -la`) through to the remote shell.
	cmd.Flags().SetInterspersed(false)
	cmd.Flags().StringVarP(&name, "name", "n", "", "Installation name (defaults to current)")
	registerNameFlagCompletion(cmd, deps)
	return cmd
}

func newDestroyCmd(deps cliDeps) *cobra.Command {
	var (
		name string
		yes  bool
	)

	cmd := &cobra.Command{
		Use:   "destroy",
		Short: "Delete all cloud resources for an Installation",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfgPath, cfg, err := loadUserConfig(deps)
			if err != nil {
				return err
			}
			inst, err := resolveInstallation(cfg, name, deps)
			if err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			if inst.EffectiveProvider() == "aws" {
				fn := inst.AWSLambdaFunction
				if fn == "" {
					fn = inst.ControllerApp
				}
				if !yes {
					fmt.Fprintf(
						out,
						"Delete AWS Installation %s (Lambda %s, EC2 %s, EBS %s, DynamoDB %s)? [y/N]: ",
						inst.Name, fn, inst.HostID, inst.HostVolumeID, inst.AWSDynamoTable,
					)
					answer, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
					if err != nil && !errors.Is(err, io.EOF) {
						return err
					}
					trimmed := strings.ToLower(strings.TrimSpace(answer))
					if trimmed != "y" && trimmed != "yes" {
						fmt.Fprintln(out, "Aborted.")
						return nil
					}
				}

				profile := awsinstaller.ResolveDefaultAWSProfile("", inst.AWSProfile, deps.homeDir, deps.getenv)
				clients, err := buildAWSClients(cmd.Context(), inst.Region, profile, deps)
				if err != nil {
					return err
				}
				if err := awsinstaller.Destroy(cmd.Context(), clients, awsinstaller.DestroyTarget{
					InstallationName: inst.Name,
					HostID:           inst.HostID,
					HostVolumeID:     inst.HostVolumeID,
					LambdaFunction:   fn,
					DynamoTable:      inst.AWSDynamoTable,
					LaunchTemplateID: inst.AWSLaunchTemplateID,
					SecurityGroupID:  inst.AWSSecurityGroupID,
					ControllerRole:   inst.AWSControllerRole,
					HostRole:         inst.AWSHostRole,
					HostProfile:      inst.AWSHostProfile,
				}); err != nil {
					return err
				}

				cfg.Remove(inst.Name)
				if err := userconfig.Save(cfgPath, cfg); err != nil {
					return err
				}
				fmt.Fprintf(out, "Destroyed Installation %s.\n", inst.Name)
				return nil
			}

			if !yes {
				fmt.Fprintf(out, "Delete Fly Apps %s and %s? [y/N]: ", inst.HostApp, inst.ControllerApp)
				answer, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
				if err != nil && !errors.Is(err, io.EOF) {
					return err
				}
				trimmed := strings.ToLower(strings.TrimSpace(answer))
				if trimmed != "y" && trimmed != "yes" {
					fmt.Fprintln(out, "Aborted.")
					return nil
				}
			}

			for _, app := range []string{inst.HostApp, inst.ControllerApp} {
				_, stderr, err := deps.runner.Run(cmd.Context(), installer.CommandSpec{
					Name: "fly",
					Args: []string{"apps", "destroy", app, "--yes"},
				})
				if err != nil {
					return fmt.Errorf("destroy Fly App %s: %w (%s)", app, err, strings.TrimSpace(stderr))
				}
			}

			cfg.Remove(inst.Name)
			if err := userconfig.Save(cfgPath, cfg); err != nil {
				return err
			}
			fmt.Fprintf(out, "Destroyed Installation %s.\n", inst.Name)
			return nil
		},
	}

	cmd.Flags().StringVarP(&name, "name", "n", "", "Installation name (defaults to current)")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip confirmation prompt")
	registerNameFlagCompletion(cmd, deps)
	return cmd
}

func newListCmd(deps cliDeps) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List saved Installations",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, cfg, err := loadUserConfig(deps)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			names := cfg.SortedNames()
			if len(names) == 0 {
				fmt.Fprintln(out, "No saved Installations. Run `orca-host deploy` to create one.")
				return nil
			}
			folderInst, hasFolderInst := cfg.FindByManifestPath(detectLocalManifestPath(deps))
			for _, name := range names {
				inst := cfg.Installations[name]
				marker := " "
				if name == cfg.Current {
					marker = "*"
				}
				providerTag := ""
				if inst.EffectiveProvider() == "aws" {
					providerTag = "[aws] "
				}
				suffix := ""
				if hasFolderInst && name == folderInst.Name {
					suffix = " [folder]"
				}
				fmt.Fprintf(out, "%s %s  %s(%s -> %s, %s)%s\n", marker, inst.Name, providerTag, inst.ControllerApp, inst.HostApp, inst.Region, suffix)
			}
			return nil
		},
	}
}

func newUseCmd(deps cliDeps) *cobra.Command {
	return &cobra.Command{
		Use:               "use <name>",
		Short:             "Switch the active default Installation",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeInstallationNames(deps),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfgPath, cfg, err := loadUserConfig(deps)
			if err != nil {
				return err
			}
			if err := cfg.Use(args[0]); err != nil {
				return err
			}
			if err := userconfig.Save(cfgPath, cfg); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Active Installation set to %s.\n", cfg.Current)
			return nil
		},
	}
}

func requirePrimaryHostMachine(ctx context.Context, flyClient installer.FlyClient, hostApp string) (flyapi.Machine, error) {
	machines, err := flyClient.ListMachines(ctx, hostApp)
	if err != nil {
		return flyapi.Machine{}, err
	}
	if len(machines) == 0 {
		return flyapi.Machine{}, fmt.Errorf("no Fly Machine found in %s", hostApp)
	}
	return machines[0], nil
}
