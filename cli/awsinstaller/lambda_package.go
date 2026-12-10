package awsinstaller

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hosted-orca/cli/installer"
)

func loadOrBuildControllerZip(
	ctx context.Context,
	runner installer.CommandRunner,
	zipPath string,
	repoRoot string,
) ([]byte, error) {
	if trimmedZip := strings.TrimSpace(zipPath); trimmedZip != "" {
		raw, err := os.ReadFile(trimmedZip)
		if err != nil {
			return nil, fmt.Errorf("read --controller-zip %s: %w", trimmedZip, err)
		}
		if len(raw) == 0 {
			return nil, fmt.Errorf("read --controller-zip %s: file is empty", trimmedZip)
		}
		return raw, nil
	}

	root := strings.TrimSpace(repoRoot)
	controllerDir := filepath.Join(root, "controller")
	lambdaEntry := filepath.Join(controllerDir, "cmd", "lambda", "main.go")
	if root == "" {
		return nil, errors.New("AWS Lambda controller package is missing: pass --controller-zip or run inside the Hosted Orca repository with --repo-root")
	}
	if _, err := os.Stat(lambdaEntry); err != nil {
		return nil, fmt.Errorf("AWS Lambda controller source not found at %s: pass --controller-zip or --repo-root", lambdaEntry)
	}
	if runner == nil {
		return nil, errors.New("command runner is required to build AWS Lambda controller")
	}

	tmpDir, err := os.MkdirTemp("", "orca-aws-lambda-build-*")
	if err != nil {
		return nil, fmt.Errorf("create temp build dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	bootstrapPath := filepath.Join(tmpDir, "bootstrap")
	_, stderr, err := runner.Run(ctx, installer.CommandSpec{
		Name: "go",
		Args: []string{"build", "-tags", "lambda.norpc", "-o", bootstrapPath, "./cmd/lambda"},
		Dir:  controllerDir,
		Env:  []string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=arm64"},
	})
	if err != nil {
		return nil, fmt.Errorf("build AWS Lambda controller binary: %w (%s)", err, strings.TrimSpace(stderr))
	}

	binaryBytes, err := os.ReadFile(bootstrapPath)
	if err != nil {
		return nil, fmt.Errorf("read built Lambda bootstrap binary: %w", err)
	}
	return packageBootstrapZip(binaryBytes)
}

func packageBootstrapZip(binaryBytes []byte) ([]byte, error) {
	if len(binaryBytes) == 0 {
		return nil, errors.New("Lambda bootstrap binary is empty")
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	hdr := &zip.FileHeader{
		Name:   "bootstrap",
		Method: zip.Deflate,
	}
	hdr.SetMode(0o755)
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return nil, fmt.Errorf("create zip bootstrap entry: %w", err)
	}
	if _, err := w.Write(binaryBytes); err != nil {
		return nil, fmt.Errorf("write zip bootstrap entry: %w", err)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("close Lambda zip archive: %w", err)
	}
	return buf.Bytes(), nil
}
