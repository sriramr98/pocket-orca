package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	awsclient "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/hosted-orca/controller/hosthelper"
	"github.com/hosted-orca/controller/server"
)

const (
	defaultSSMPollInterval = 500 * time.Millisecond
	defaultSSMPollTimeout  = 25 * time.Second
	defaultContainerName   = "orca-host"
)

// SSMAPI defines the AWS Systems Manager operations used by SSMHelper.
type SSMAPI interface {
	SendCommand(ctx context.Context, params *ssm.SendCommandInput, optFns ...func(*ssm.Options)) (*ssm.SendCommandOutput, error)
	GetCommandInvocation(ctx context.Context, params *ssm.GetCommandInvocationInput, optFns ...func(*ssm.Options)) (*ssm.GetCommandInvocationOutput, error)
}

// SSMHelper invokes orca-ide inside the EC2 Orca Host container over AWS SSM.
type SSMHelper struct {
	client        SSMAPI
	containerName string
	pollInterval  time.Duration
	pollTimeout   time.Duration
}

var _ server.HelperClient = (*SSMHelper)(nil)

// SSMHelperConfig configures an SSMHelper.
type SSMHelperConfig struct {
	Client        SSMAPI
	ContainerName string
	PollInterval  time.Duration
	PollTimeout   time.Duration
}

// NewSSMHelper creates an SSM-backed server.HelperClient with default polling timings.
func NewSSMHelper(client SSMAPI) *SSMHelper {
	return NewSSMHelperWithConfig(SSMHelperConfig{Client: client})
}

// NewSSMHelperWithConfig creates an SSM-backed server.HelperClient from cfg.
func NewSSMHelperWithConfig(cfg SSMHelperConfig) *SSMHelper {
	containerName := strings.TrimSpace(cfg.ContainerName)
	if containerName == "" {
		containerName = defaultContainerName
	}
	pollInterval := cfg.PollInterval
	if pollInterval <= 0 {
		pollInterval = defaultSSMPollInterval
	}
	pollTimeout := cfg.PollTimeout
	if pollTimeout <= 0 {
		pollTimeout = defaultSSMPollTimeout
	}
	return &SSMHelper{
		client:        cfg.Client,
		containerName: containerName,
		pollInterval:  pollInterval,
		pollTimeout:   pollTimeout,
	}
}

// RelayStatus queries orca-ide auth status inside the EC2 Orca Host container.
func (h *SSMHelper) RelayStatus(ctx context.Context, hostID string) (hosthelper.RelayStatus, error) {
	res, err := h.runContainerCommand(ctx, hostID, "orca-ide auth status --json")
	if err != nil {
		return hosthelper.RelayStatus{}, err
	}
	if res.status == ssmtypes.CommandInvocationStatusSuccess {
		return hosthelper.RelayStatus{SignedIn: true}, nil
	}
	if res.status == ssmtypes.CommandInvocationStatusFailed && res.responseCode == 1 && !looksLikeDockerError(res.stderr) {
		return hosthelper.RelayStatus{SignedIn: false}, nil
	}
	return hosthelper.RelayStatus{}, fmt.Errorf("ssm relay status failed (%s, exit %d): %s", res.status, res.responseCode, strings.TrimSpace(res.stderr))
}

// CreateMobilePairing runs orca-ide pair --mobile --relay --json inside the EC2 Orca Host container.
func (h *SSMHelper) CreateMobilePairing(ctx context.Context, hostID string) (hosthelper.MobilePairingOffer, error) {
	res, err := h.runContainerCommand(ctx, hostID, "orca-ide pair --mobile --relay --json")
	if err != nil {
		return hosthelper.MobilePairingOffer{}, err
	}
	if res.status != ssmtypes.CommandInvocationStatusSuccess {
		return hosthelper.MobilePairingOffer{}, fmt.Errorf("ssm create mobile pairing failed (%s, exit %d): %s", res.status, res.responseCode, strings.TrimSpace(res.stderr))
	}
	pairingURL := extractPairingURL(res.stdout)
	if pairingURL == "" {
		return hosthelper.MobilePairingOffer{}, errors.New("missing pairing url in orca output")
	}
	return hosthelper.MobilePairingOffer{PairingURL: pairingURL}, nil
}

type commandResult struct {
	status       ssmtypes.CommandInvocationStatus
	responseCode int32
	stdout       string
	stderr       string
}

func (h *SSMHelper) runContainerCommand(ctx context.Context, hostID, containerCmd string) (commandResult, error) {
	trimmedHost := strings.TrimSpace(hostID)
	if trimmedHost == "" {
		return commandResult{}, errors.New("orca host ID is required")
	}
	if h.client == nil {
		return commandResult{}, errors.New("ssm client is not configured")
	}

	script := fmt.Sprintf("docker exec %s sh -lc %s", h.containerName, posixSingleQuote(containerCmd))
	sendOut, err := h.client.SendCommand(ctx, &ssm.SendCommandInput{
		DocumentName: awsclient.String("AWS-RunShellScript"),
		InstanceIds:  []string{trimmedHost},
		Parameters: map[string][]string{
			"commands": {script},
		},
	})
	if err != nil {
		return commandResult{}, fmt.Errorf("ssm send command: %w", err)
	}
	if sendOut == nil || sendOut.Command == nil || awsclient.ToString(sendOut.Command.CommandId) == "" {
		return commandResult{}, errors.New("ssm send command: missing command ID")
	}
	commandID := awsclient.ToString(sendOut.Command.CommandId)

	deadline := time.Now().Add(h.pollTimeout)
	for {
		inv, err := h.client.GetCommandInvocation(ctx, &ssm.GetCommandInvocationInput{
			CommandId:  awsclient.String(commandID),
			InstanceId: awsclient.String(trimmedHost),
		})
		if err != nil {
			if !isAPIErrorCode(err, "InvocationDoesNotExist") {
				return commandResult{}, fmt.Errorf("ssm get command invocation: %w", err)
			}
		} else {
			switch inv.Status {
			case ssmtypes.CommandInvocationStatusSuccess, ssmtypes.CommandInvocationStatusFailed:
				return commandResult{
					status:       inv.Status,
					responseCode: inv.ResponseCode,
					stdout:       awsclient.ToString(inv.StandardOutputContent),
					stderr:       awsclient.ToString(inv.StandardErrorContent),
				}, nil
			case ssmtypes.CommandInvocationStatusCancelled,
				ssmtypes.CommandInvocationStatusTimedOut,
				ssmtypes.CommandInvocationStatusCancelling:
				return commandResult{}, fmt.Errorf("ssm command %s ended with status %s", commandID, inv.Status)
			}
		}

		if time.Now().After(deadline) {
			return commandResult{}, fmt.Errorf("timed out waiting for ssm command %s", commandID)
		}

		timer := time.NewTimer(h.pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return commandResult{}, fmt.Errorf("wait for ssm command %s: %w", commandID, ctx.Err())
		case <-timer.C:
		}
	}
}

func looksLikeDockerError(stderr string) bool {
	lower := strings.ToLower(stderr)
	return strings.Contains(lower, "error response from daemon") ||
		strings.Contains(lower, "no such container") ||
		strings.Contains(lower, "cannot connect to the docker daemon") ||
		strings.Contains(lower, "permission denied")
}

func extractPairingURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		start := strings.IndexByte(trimmed, '{')
		end := strings.LastIndexByte(trimmed, '}')
		if start >= 0 && end > start {
			_ = json.Unmarshal([]byte(trimmed[start:end+1]), &parsed)
		}
	}
	if parsed != nil {
		if found := findPairingURL(parsed); found != "" {
			return found
		}
	}
	for _, field := range strings.Fields(trimmed) {
		cleaned := strings.Trim(field, `"'(),[]{}<>`)
		if strings.HasPrefix(cleaned, "orca://") {
			return cleaned
		}
	}
	return ""
}

func findPairingURL(m map[string]any) string {
	for _, key := range []string{"pairingUrl", "pairing_url", "url", "deepLink", "link"} {
		if val, ok := m[key].(string); ok && strings.TrimSpace(val) != "" {
			return strings.TrimSpace(val)
		}
	}
	for _, nestedKey := range []string{"result", "data"} {
		if nested, ok := m[nestedKey].(map[string]any); ok {
			if found := findPairingURL(nested); found != "" {
				return found
			}
		}
	}
	return ""
}

func posixSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
