// Package config creates Fly.io app configurations for the Lifecycle Controller and Orca Host.
package config

import (
	"fmt"
	"strings"
)

const (
	DefaultRegion  = "sin"
	FallbackRegion = "bom"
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
	r := normalizeRegion(region)
	return fmt.Sprintf(`primary_region = %q

[build]
  dockerfile = "Dockerfile"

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
`, r)
}

// RenderHostFlyTOML builds the Fly.io configuration for the Orca Host.
func RenderHostFlyTOML(region string) string {
	return RenderHostFlyTOMLWithDockerfile(region, "Dockerfile")
}

// RenderHostFlyTOMLWithDockerfile builds the Fly.io configuration for the Orca
// Host using the given Dockerfile in the [build] section. The Toolchain build
// uses a generated Dockerfile, so this lets the caller point the build at it
// while keeping the same volume mount so Host State is preserved.
func RenderHostFlyTOMLWithDockerfile(region, dockerfile string) string {
	r := normalizeRegion(region)
	return fmt.Sprintf(`primary_region = %q

[build]
  dockerfile = %q

[[vm]]
  size = "shared-cpu-2x"
  memory = "4gb"

[[mounts]]
  source = "orca_data"
  destination = "/data"

[[restart]]
  policy = "on-failure"
`, r, dockerfile)
}

func normalizeRegion(region string) string {
	validated, err := ValidateRegion(region)
	if err != nil {
		return DefaultRegion
	}
	return validated
}
