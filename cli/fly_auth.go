package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/hosted-orca/cli/flyapi"
	"github.com/hosted-orca/cli/installer"
)

func buildFlyClient(ctx context.Context, flagToken string, deps cliDeps) (installer.FlyClient, error) {
	tokenFunc, initialToken := resolveFlyTokenSource(ctx, flagToken, deps.getenv, deps.runner)
	if initialToken == "" {
		return nil, errors.New("Fly API token is required; run `fly auth login` or set FLY_API_TOKEN")
	}
	if deps.newFlyClient != nil {
		return deps.newFlyClient(initialToken), nil
	}
	return flyapi.NewClient(flyapi.Config{
		APIToken:  initialToken,
		TokenFunc: tokenFunc,
	}), nil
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
