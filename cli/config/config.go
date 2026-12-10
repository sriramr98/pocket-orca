// Package config creates Fly.io app configurations for the Lifecycle Controller and Orca Host.
package config

import (
	"fmt"
	"strings"
)

const (
	DefaultRegion          = "sin"
	FallbackRegion         = "bom"
	DefaultControllerImage = "ghcr.io/sriramr98/hosted-orca-controller:latest"
	DefaultHostImage       = "ghcr.io/sriramr98/hosted-orca-host:latest"
)

// ValidateRegion restricts Fly regions to sin or optional bom (which falls back to sin).
func ValidateRegion(region string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(region))
	switch normalized {
	case "", DefaultRegion:
		return DefaultRegion, nil
	case FallbackRegion:
		return FallbackRegion, nil
	default:
		return "", fmt.Errorf("unsupported Fly region %q: only %q (or %q fallback to %q) is supported", region, DefaultRegion, FallbackRegion, DefaultRegion)
	}
}

// RenderControllerFlyTOML builds the Fly.io configuration for the Lifecycle Controller.
func RenderControllerFlyTOML(region string) string {
	return renderControllerFlyTOML(region, `dockerfile = "Dockerfile"`)
}

// RenderControllerFlyTOMLWithImage builds the Fly.io configuration for the Lifecycle Controller using a pre-built image.
func RenderControllerFlyTOMLWithImage(region, image string) string {
	return renderControllerFlyTOML(region, fmt.Sprintf("image = %q", image))
}

func renderControllerFlyTOML(region, buildLine string) string {
	r := normalizeRegion(region)
	return fmt.Sprintf(`primary_region = %q

[build]
  %s

[env]
  PORT = "8080"
  CONTROLLER_DATA_DIR = "/data"

[http_service]
  internal_port = 8080
  force_https = true
  auto_stop_machines = "stop"
  auto_start_machines = true
  min_machines_running = 0

[[vm]]
  size = "shared-cpu-1x"
  memory = "256mb"

[[mounts]]
  source = "controller_data"
  destination = "/data"

[[restart]]
  policy = "on-failure"
`, r, buildLine)
}

// RenderHostFlyTOML builds the Fly.io configuration for the Orca Host.
func RenderHostFlyTOML(region string) string {
	return RenderHostFlyTOMLWithDockerfile(region, "Dockerfile")
}

// RenderHostFlyTOMLWithDockerfile builds the Fly.io configuration for the Orca
// Host using the given Dockerfile in the [build] section.
func RenderHostFlyTOMLWithDockerfile(region, dockerfile string) string {
	return renderHostFlyTOML(region, fmt.Sprintf("dockerfile = %q", dockerfile))
}

// RenderHostFlyTOMLWithImage builds the Fly.io configuration for the Orca Host using a pre-built image.
func RenderHostFlyTOMLWithImage(region, image string) string {
	return renderHostFlyTOML(region, fmt.Sprintf("image = %q", image))
}

func renderHostFlyTOML(region, buildLine string) string {
	r := normalizeRegion(region)
	return fmt.Sprintf(`primary_region = %q

[build]
  %s

[[vm]]
  size = "shared-cpu-2x"
  memory = "4gb"

[[mounts]]
  source = "orca_data"
  destination = "/data"

[[restart]]
  policy = "on-failure"
`, r, buildLine)
}

func normalizeRegion(region string) string {
	validated, err := ValidateRegion(region)
	if err != nil {
		return DefaultRegion
	}
	return validated
}
