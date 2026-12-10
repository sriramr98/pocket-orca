package aws

import (
	"context"
	"fmt"
	"strings"

	awsclient "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/hosted-orca/controller/hostprovider"
)

var ec2StateMap = map[ec2types.InstanceStateName]hostprovider.HostState{
	ec2types.InstanceStateNameStopped:      hostprovider.HostStateStopped,
	ec2types.InstanceStateNamePending:      hostprovider.HostStateStarting,
	ec2types.InstanceStateNameRunning:      hostprovider.HostStateStarted,
	ec2types.InstanceStateNameStopping:     hostprovider.HostStateStopping,
	ec2types.InstanceStateNameShuttingDown: hostprovider.HostStateMissing,
	ec2types.InstanceStateNameTerminated:   hostprovider.HostStateMissing,
}

// Status queries the EC2 instance state for hostID and maps it to HostStatus.
func (p *Provider) Status(ctx context.Context, hostID string) (hostprovider.HostStatus, error) {
	trimmedID := strings.TrimSpace(hostID)
	if trimmedID == "" {
		return hostprovider.HostStatus{State: hostprovider.HostStateMissing}, nil
	}
	if p.ec2 == nil {
		return hostprovider.HostStatus{}, fmt.Errorf("ec2 client is not configured")
	}

	out, err := p.ec2.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
		InstanceIds: []string{trimmedID},
	})
	if err != nil {
		if isAPIErrorCode(err, "InvalidInstanceID.NotFound") {
			return hostprovider.HostStatus{State: hostprovider.HostStateMissing, HostID: trimmedID}, nil
		}
		return hostprovider.HostStatus{}, fmt.Errorf("ec2 describe instances: %w", err)
	}

	inst, ok := findInstance(out, trimmedID)
	if !ok {
		return hostprovider.HostStatus{State: hostprovider.HostStateMissing, HostID: trimmedID}, nil
	}

	var stateName ec2types.InstanceStateName
	if inst.State != nil {
		stateName = inst.State.Name
	}
	mapped, ok := ec2StateMap[stateName]
	if !ok {
		return hostprovider.HostStatus{}, fmt.Errorf("unsupported ec2 instance state %q", stateName)
	}

	resolvedID := awsclient.ToString(inst.InstanceId)
	if resolvedID == "" {
		resolvedID = trimmedID
	}
	return hostprovider.HostStatus{State: mapped, HostID: resolvedID}, nil
}

// Wake starts the EC2 instance for hostID and treats an already-starting or
// already-started Orca Host as a success.
func (p *Provider) Wake(ctx context.Context, hostID string) error {
	trimmedID := strings.TrimSpace(hostID)
	if trimmedID == "" {
		return fmt.Errorf("orca host ID is required")
	}
	if p.ec2 == nil {
		return fmt.Errorf("ec2 client is not configured")
	}

	_, err := p.ec2.StartInstances(ctx, &ec2.StartInstancesInput{
		InstanceIds: []string{trimmedID},
	})
	if err == nil {
		return nil
	}
	if isAPIErrorCode(err, "IncorrectInstanceState") {
		status, statusErr := p.Status(ctx, trimmedID)
		if statusErr == nil && (status.State == hostprovider.HostStateStarted || status.State == hostprovider.HostStateStarting) {
			return nil
		}
	}
	return fmt.Errorf("ec2 start instance: %w", err)
}

// Stop stops the EC2 instance for hostID and treats an already-stopping or
// already-stopped Orca Host as a success.
func (p *Provider) Stop(ctx context.Context, hostID string) error {
	trimmedID := strings.TrimSpace(hostID)
	if trimmedID == "" {
		return fmt.Errorf("orca host ID is required")
	}
	if p.ec2 == nil {
		return fmt.Errorf("ec2 client is not configured")
	}

	_, err := p.ec2.StopInstances(ctx, &ec2.StopInstancesInput{
		InstanceIds: []string{trimmedID},
	})
	if err == nil {
		return nil
	}
	if isAPIErrorCode(err, "IncorrectInstanceState") {
		status, statusErr := p.Status(ctx, trimmedID)
		if statusErr == nil && (status.State == hostprovider.HostStateStopped || status.State == hostprovider.HostStateStopping) {
			return nil
		}
	}
	return fmt.Errorf("ec2 stop instance: %w", err)
}

func findInstance(out *ec2.DescribeInstancesOutput, hostID string) (ec2types.Instance, bool) {
	if out == nil {
		return ec2types.Instance{}, false
	}
	for _, res := range out.Reservations {
		for _, inst := range res.Instances {
			if awsclient.ToString(inst.InstanceId) == hostID || len(out.Reservations) == 1 && len(res.Instances) == 1 {
				return inst, true
			}
		}
	}
	return ec2types.Instance{}, false
}
