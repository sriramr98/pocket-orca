// Package config creates Fly.io app configurations for the Lifecycle Controller and Orca Host.
package config

import (
	"fmt"
	"strings"
)

const DefaultRegion = "sin"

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
	r := normalizeRegion(region)
	return fmt.Sprintf(`primary_region = %q

[build]
  dockerfile = "Dockerfile"

[[vm]]
  size = "shared-cpu-2x"
  memory = "4gb"

[[mounts]]
  source = "orca_data"
  destination = "/data"

[[restart]]
  policy = "on-failure"
`, r)
}

func normalizeRegion(region string) string {
	trimmed := strings.TrimSpace(region)
	if trimmed == "" {
		return DefaultRegion
	}
	return trimmed
}
