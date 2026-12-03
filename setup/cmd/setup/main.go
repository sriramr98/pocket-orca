// Command setup provisions a Hosted Orca Installation on Fly.io from macOS.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/hosted-orca/setup/config"
	"github.com/hosted-orca/setup/flyapi"
	"github.com/hosted-orca/setup/installer"
	"github.com/hosted-orca/setup/manifest"
)

func main() {
	if err := runCLI(
		context.Background(),
		os.Args[1:],
		os.Getenv,
		os.Stdin,
		os.Stdout,
		os.Stderr,
		installer.ExecRunner{},
		nil,
	); err != nil {
		fmt.Fprintf(os.Stderr, "Setup failed: %v\n", err)
		os.Exit(1)
	}
}

func runCLI(
	ctx context.Context,
	args []string,
	getenv func(string) string,
	stdin io.Reader,
	stdout io.Writer,
	stderr io.Writer,
	runner installer.CommandRunner,
	newFlyClient func(token string) installer.FlyClient,
) error {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		controllerApp     = fs.String("controller-app", "", "Fly App name for the Lifecycle Controller")
		hostApp           = fs.String("host-app", "", "Fly App name for the Orca Host")
		orgSlug           = fs.String("org", "personal", "Fly organization slug")
		region            = fs.String("region", config.DefaultRegion, "Fly region: sin or bom (falls back to sin)")
		hostVolumeGB      = fs.Int("host-volume-gb", 40, "Orca Host Fly Volume size in GB (1-5 on Fly Free plan, 40 default)")
		repoRoot          = fs.String("repo-root", "", "Path to the Hosted Orca repository root")
		flyToken          = fs.String("fly-token", "", "Fly API token (defaults to FLY_API_TOKEN or fly auth token)")
		githubPAT         = fs.String("github-pat", "", "Fine-grained GitHub PAT for selected repositories")
		skipHostBootstrap = fs.Bool("skip-host-bootstrap", false, "Skip remote Orca Relay, GitHub PAT, and Orca Pairing steps")
		manifestPath      = fs.String("manifest", "", "Path to the Host Manifest (host.yaml)")
	)

	if err := fs.Parse(args); err != nil {
		return err
	}
	validatedRegion, err := config.ValidateRegion(*region)
	if err != nil {
		return err
	}

	if *hostVolumeGB <= 0 {
		return errors.New("Orca Host Fly Volume size must be greater than 0 GB")
	}

	var hostManifest *manifest.Manifest
	if strings.TrimSpace(*manifestPath) != "" {
		data, readErr := os.ReadFile(*manifestPath)
		if readErr != nil {
			return fmt.Errorf("read Host Manifest: %w", readErr)
		}
		parsed, parseErr := manifest.Parse(data)
		if parseErr != nil {
			return parseErr
		}
		hostManifest = &parsed
	}

	inReader := bufio.NewReader(stdin)

	ctrlAppName := strings.TrimSpace(*controllerApp)
	if ctrlAppName == "" {
		var err error
		ctrlAppName, err = promptLine(inReader, stdout, "Enter Lifecycle Controller Fly App name: ")
		if err != nil {
			return err
		}
	}
	if ctrlAppName == "" {
		return errors.New("Lifecycle Controller Fly App name is required")
	}

	hostAppName := strings.TrimSpace(*hostApp)
	if hostAppName == "" {
		var err error
		hostAppName, err = promptLine(inReader, stdout, "Enter Orca Host Fly App name: ")
		if err != nil {
			return err
		}
	}
	if hostAppName == "" {
		return errors.New("Orca Host Fly App name is required")
	}

	tokenFunc, initialToken := resolveFlyTokenSource(ctx, *flyToken, getenv, runner)
	if initialToken == "" {
		return errors.New("Fly API token is required; run fly auth login or set FLY_API_TOKEN")
	}

	cwd, _ := os.Getwd()
	resolvedRoot := resolveRepoRoot(*repoRoot, cwd)

	var flyClient installer.FlyClient
	if newFlyClient != nil {
		flyClient = newFlyClient(initialToken)
	} else {
		flyClient = flyapi.NewClient(flyapi.Config{
			APIToken:  initialToken,
			TokenFunc: tokenFunc,
		})
	}

	result, err := installer.Run(ctx, installer.Dependencies{
		Fly:    flyClient,
		Runner: runner,
		In:     inReader,
		Out:    stdout,
	}, installer.Options{
		ControllerApp:     ctrlAppName,
		HostApp:           hostAppName,
		OrgSlug:           *orgSlug,
		Region:            validatedRegion,
		HostVolumeSizeGB:  *hostVolumeGB,
		RepoRoot:          resolvedRoot,
		GitHubPAT:         *githubPAT,
		SkipHostBootstrap: *skipHostBootstrap,
		Manifest:          hostManifest,
	})
	if err != nil {
		return err
	}

	fmt.Fprintln(stdout, "Setup complete.")
	fmt.Fprintf(stdout, "Lifecycle Controller: %s (%s)\n", result.ControllerApp, result.ControllerURL)
	fmt.Fprintf(stdout, "Orca Host:            %s (machine %s, volume %s)\n", result.HostApp, result.HostID, result.HostVolumeID)
	return nil
}

func promptLine(reader *bufio.Reader, out io.Writer, prompt string) (string, error) {
	fmt.Fprint(out, prompt)
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func resolveFlyTokenSource(
	ctx context.Context,
	flagToken string,
	getenv func(string) string,
	runner installer.CommandRunner,
) (func(context.Context) (string, error), string) {
	for _, candidate := range []string{
		flagToken,
		getenv("FLY_API_TOKEN"),
		getenv("FLY_ACCESS_TOKEN"),
	} {
		if trimmed := strings.TrimSpace(candidate); trimmed != "" {
			return nil, trimmed
		}
	}
	if runner == nil {
		return nil, ""
	}
	initial := fetchCLIFlyToken(ctx, runner)
	if initial == "" {
		return nil, ""
	}

	const refreshInterval = 30 * time.Second
	var (
		mu        sync.Mutex
		cached    = initial
		fetchedAt = time.Now()
	)
	tokenFunc := func(callCtx context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if time.Since(fetchedAt) < refreshInterval && cached != "" {
			return cached, nil
		}
		refreshed := fetchCLIFlyToken(callCtx, runner)
		if refreshed == "" {
			return "", errors.New("fly auth token returned an empty token")
		}
		cached = refreshed
		fetchedAt = time.Now()
		return cached, nil
	}
	return tokenFunc, initial
}

func fetchCLIFlyToken(ctx context.Context, runner installer.CommandRunner) string {
	stdout, _, err := runner.Run(ctx, installer.CommandSpec{
		Name: "fly",
		Args: []string{"auth", "token"},
	})
	if err != nil {
		return ""
	}
	return strings.TrimSpace(stdout)
}

func resolveRepoRoot(flagRoot, cwd string) string {
	if trimmed := strings.TrimSpace(flagRoot); trimmed != "" {
		return trimmed
	}
	candidates := []string{cwd, filepath.Dir(cwd)}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if hasRepoMarkers(candidate) {
			return candidate
		}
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
