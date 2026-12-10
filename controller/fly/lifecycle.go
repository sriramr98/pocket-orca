package fly

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/hosted-orca/controller/hostprovider"
)

var flyStateMap = map[string]hostprovider.HostState{
	"stopped":    hostprovider.HostStateStopped,
	"created":    hostprovider.HostStateStopped,
	"suspended":  hostprovider.HostStateStopped,
	"starting":   hostprovider.HostStateStarting,
	"started":    hostprovider.HostStateStarted,
	"stopping":   hostprovider.HostStateStopping,
	"destroyed":  hostprovider.HostStateMissing,
	"destroying": hostprovider.HostStateMissing,
}

// Status queries the Fly Machine state for hostID and maps it to HostStatus.
func (p *Provider) Status(ctx context.Context, hostID string) (hostprovider.HostStatus, error) {
	if strings.TrimSpace(hostID) == "" {
		return hostprovider.HostStatus{State: hostprovider.HostStateMissing}, nil
	}

	endpoint := fmt.Sprintf(
		"%s/v1/apps/%s/machines/%s",
		p.baseURL,
		url.PathEscape(p.appName),
		url.PathEscape(hostID),
	)
	var m machineResponse
	if err := p.doJSON(ctx, http.MethodGet, endpoint, nil, &m); err != nil {
		var statusErr *httpStatusError
		if errors.As(err, &statusErr) && statusErr.statusCode == http.StatusNotFound {
			return hostprovider.HostStatus{State: hostprovider.HostStateMissing, HostID: hostID}, nil
		}
		return hostprovider.HostStatus{}, fmt.Errorf("fly machine status: %w", err)
	}

	mapped, ok := flyStateMap[strings.ToLower(strings.TrimSpace(m.State))]
	if !ok {
		return hostprovider.HostStatus{}, fmt.Errorf("unsupported fly machine state %q", m.State)
	}

	resolvedID := m.ID
	if resolvedID == "" {
		resolvedID = hostID
	}
	return hostprovider.HostStatus{State: mapped, HostID: resolvedID}, nil
}

// Wake starts the Fly Machine for hostID and treats an already-started Orca Host as a success.
func (p *Provider) Wake(ctx context.Context, hostID string) error {
	return p.postMachineAction(
		ctx,
		hostID,
		"start",
		hostprovider.HostStateStarted,
		[]string{"already started", "already running"},
	)
}

// Stop stops the Fly Machine for hostID and treats an already-stopped Orca Host as a success.
func (p *Provider) Stop(ctx context.Context, hostID string) error {
	return p.postMachineAction(
		ctx,
		hostID,
		"stop",
		hostprovider.HostStateStopped,
		[]string{"already stopped", "already stopping"},
	)
}

func (p *Provider) postMachineAction(
	ctx context.Context,
	hostID string,
	action string,
	idempotentState hostprovider.HostState,
	idempotentSubstrings []string,
) error {
	if strings.TrimSpace(hostID) == "" {
		return fmt.Errorf("orca host ID is required")
	}

	endpoint := fmt.Sprintf(
		"%s/v1/apps/%s/machines/%s/%s",
		p.baseURL,
		url.PathEscape(p.appName),
		url.PathEscape(hostID),
		url.PathEscape(action),
	)
	err := p.doJSON(ctx, http.MethodPost, endpoint, nil, nil)
	if err == nil {
		return nil
	}

	var statusErr *httpStatusError
	if errors.As(err, &statusErr) {
		if isIdempotentConflict(statusErr.statusCode, statusErr.body, idempotentSubstrings) {
			return nil
		}
		if statusErr.statusCode == http.StatusConflict || statusErr.statusCode == http.StatusPreconditionFailed {
			if status, statusCheckErr := p.Status(ctx, hostID); statusCheckErr == nil && status.State == idempotentState {
				return nil
			}
		}
	}

	return fmt.Errorf("fly machine %s: %w", action, err)
}

func isIdempotentConflict(statusCode int, bodyText string, idempotentSubstrings []string) bool {
	if statusCode != http.StatusBadRequest &&
		statusCode != http.StatusConflict &&
		statusCode != http.StatusPreconditionFailed &&
		statusCode != http.StatusUnprocessableEntity {
		return false
	}
	lowerBody := strings.ToLower(bodyText)
	for _, needle := range idempotentSubstrings {
		if strings.Contains(lowerBody, needle) {
			return true
		}
	}
	return false
}
