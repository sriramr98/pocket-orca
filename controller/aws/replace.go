package aws

import (
	"context"
	"fmt"
	"strings"
	"time"

	awsclient "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/hosted-orca/controller/hostprovider"
)

// ReplaceHost launches a replacement EC2 instance from the Launch Template
// with a new encrypted gp3 EBS volume restored from snapshotID.
func (p *Provider) ReplaceHost(
	ctx context.Context,
	current hostprovider.HostRef,
	snapshotID string,
) (hostprovider.ReplacementResult, error) {
	trimmedVol := strings.TrimSpace(current.VolumeID)
	trimmedSnap := strings.TrimSpace(snapshotID)
	if trimmedVol == "" {
		return hostprovider.ReplacementResult{}, fmt.Errorf("orca host volume ID is required")
	}
	if trimmedSnap == "" {
		return hostprovider.ReplacementResult{}, fmt.Errorf("snapshot ID is required")
	}
	if p.ec2 == nil {
		return hostprovider.ReplacementResult{}, fmt.Errorf("ec2 client is not configured")
	}
	if p.launchTemplateID == "" {
		return hostprovider.ReplacementResult{}, fmt.Errorf("aws launch template ID is required")
	}

	snap, err := p.validateSnapshot(ctx, trimmedVol, trimmedSnap)
	if err != nil {
		return hostprovider.ReplacementResult{}, err
	}

	targetSizeGB := p.resolveTargetVolumeSize(ctx, trimmedVol, awsclient.ToInt32(snap.VolumeSize))
	subnetID := p.lookupSubnetID(ctx, strings.TrimSpace(current.HostID))

	runInput := &ec2.RunInstancesInput{
		MinCount: awsclient.Int32(1),
		MaxCount: awsclient.Int32(1),
		LaunchTemplate: &ec2types.LaunchTemplateSpecification{
			LaunchTemplateId: awsclient.String(p.launchTemplateID),
			Version:          awsclient.String("$Latest"),
		},
		BlockDeviceMappings: []ec2types.BlockDeviceMapping{
			{
				DeviceName: awsclient.String(p.dataDeviceName),
				Ebs: &ec2types.EbsBlockDevice{
					SnapshotId:          awsclient.String(trimmedSnap),
					VolumeSize:          awsclient.Int32(targetSizeGB),
					VolumeType:          ec2types.VolumeTypeGp3,
					Encrypted:           awsclient.Bool(true),
					DeleteOnTermination: awsclient.Bool(false),
				},
			},
		},
		TagSpecifications: p.replacementTagSpecs(),
	}
	if subnetID != "" {
		runInput.SubnetId = awsclient.String(subnetID)
	}

	runOut, err := p.ec2.RunInstances(ctx, runInput)
	if err != nil {
		return hostprovider.ReplacementResult{}, fmt.Errorf("ec2 run replacement instance: %w", err)
	}
	if len(runOut.Instances) == 0 || awsclient.ToString(runOut.Instances[0].InstanceId) == "" {
		return hostprovider.ReplacementResult{}, fmt.Errorf("ec2 run replacement instance: missing instance ID")
	}

	newHostID := awsclient.ToString(runOut.Instances[0].InstanceId)
	newVolumeID := extractAttachedVolumeID(runOut.Instances[0], p.dataDeviceName)
	if newVolumeID == "" {
		newVolumeID, err = p.waitForAttachedVolumeID(ctx, newHostID)
		if err != nil {
			return hostprovider.ReplacementResult{}, err
		}
	}

	if volTags := installationTags(p.installationName, dataVolumeNameTag(p.installationName), "host-state"); len(volTags) > 0 {
		_, _ = p.ec2.CreateTags(ctx, &ec2.CreateTagsInput{
			Resources: []string{newVolumeID},
			Tags:      volTags,
		})
	}

	return hostprovider.ReplacementResult{
		NewHostID:   newHostID,
		NewVolumeID: newVolumeID,
		OldHostID:   strings.TrimSpace(current.HostID),
		OldVolumeID: trimmedVol,
	}, nil
}

func (p *Provider) validateSnapshot(ctx context.Context, volumeID, snapshotID string) (ec2types.Snapshot, error) {
	out, err := p.ec2.DescribeSnapshots(ctx, &ec2.DescribeSnapshotsInput{
		SnapshotIds: []string{snapshotID},
	})
	if err != nil {
		if isAPIErrorCode(err, "InvalidSnapshot.NotFound") {
			return ec2types.Snapshot{}, fmt.Errorf("snapshot %q not found", snapshotID)
		}
		return ec2types.Snapshot{}, fmt.Errorf("validate snapshot %q: %w", snapshotID, err)
	}
	if len(out.Snapshots) == 0 {
		return ec2types.Snapshot{}, fmt.Errorf("snapshot %q not found", snapshotID)
	}
	snap := out.Snapshots[0]

	snapVolumeID := awsclient.ToString(snap.VolumeId)
	if snapVolumeID != volumeID && !hasInstallationTag(snap.Tags, p.installationName) {
		return ec2types.Snapshot{}, fmt.Errorf("snapshot %q does not belong to volume %q", snapshotID, volumeID)
	}
	status := normalizeSnapshotStatus(snap.State)
	if status != "created" {
		return ec2types.Snapshot{}, fmt.Errorf("snapshot %q has status %q; expected created", snapshotID, status)
	}
	return snap, nil
}

func hasInstallationTag(tags []ec2types.Tag, installationName string) bool {
	if installationName == "" {
		return false
	}
	for _, tag := range tags {
		if awsclient.ToString(tag.Key) == tagKeyInstallation && awsclient.ToString(tag.Value) == installationName {
			return true
		}
	}
	return false
}

func (p *Provider) resolveTargetVolumeSize(ctx context.Context, currentVolumeID string, snapshotSizeGiB int32) int32 {
	size := int32(p.volumeSizeGB)
	if snapshotSizeGiB > size {
		size = snapshotSizeGiB
	}
	out, err := p.ec2.DescribeVolumes(ctx, &ec2.DescribeVolumesInput{
		VolumeIds: []string{currentVolumeID},
	})
	if err == nil && len(out.Volumes) > 0 {
		if curSize := awsclient.ToInt32(out.Volumes[0].Size); curSize > size {
			size = curSize
		}
	}
	return size
}

func (p *Provider) lookupSubnetID(ctx context.Context, hostID string) string {
	if hostID == "" {
		return ""
	}
	out, err := p.ec2.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
		InstanceIds: []string{hostID},
	})
	if err != nil {
		return ""
	}
	inst, ok := findInstance(out, hostID)
	if !ok || inst.State == nil {
		return ""
	}
	if inst.State.Name == ec2types.InstanceStateNameTerminated || inst.State.Name == ec2types.InstanceStateNameShuttingDown {
		return ""
	}
	return awsclient.ToString(inst.SubnetId)
}

func (p *Provider) replacementTagSpecs() []ec2types.TagSpecification {
	instanceName := "orca-host"
	volumeName := dataVolumeNameTag(p.installationName)
	if p.installationName != "" {
		instanceName = p.installationName + "-host"
	}
	return []ec2types.TagSpecification{
		{
			ResourceType: ec2types.ResourceTypeInstance,
			Tags:         installationTags(p.installationName, instanceName, "host"),
		},
		{
			ResourceType: ec2types.ResourceTypeVolume,
			Tags:         installationTags(p.installationName, volumeName, "host-state"),
		},
	}
}

func dataVolumeNameTag(installationName string) string {
	if installationName == "" {
		return "orca-host-data"
	}
	return installationName + "-host-data"
}

func extractAttachedVolumeID(inst ec2types.Instance, dataDeviceName string) string {
	for _, mapping := range inst.BlockDeviceMappings {
		dev := awsclient.ToString(mapping.DeviceName)
		if dev == dataDeviceName || dev == "/dev/xvdf" || dev == "/dev/sdf" {
			if mapping.Ebs != nil && awsclient.ToString(mapping.Ebs.VolumeId) != "" {
				return awsclient.ToString(mapping.Ebs.VolumeId)
			}
		}
	}
	return ""
}

func (p *Provider) waitForAttachedVolumeID(ctx context.Context, instanceID string) (string, error) {
	deadline := time.Now().Add(p.pollTimeout)
	for {
		timer := time.NewTimer(p.pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", fmt.Errorf("wait for replacement volume on %s: %w", instanceID, ctx.Err())
		case <-timer.C:
		}

		out, err := p.ec2.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
			InstanceIds: []string{instanceID},
		})
		if err == nil {
			if inst, ok := findInstance(out, instanceID); ok {
				if volID := extractAttachedVolumeID(inst, p.dataDeviceName); volID != "" {
					return volID, nil
				}
			}
		}
		if time.Now().After(deadline) {
			if err != nil {
				return "", fmt.Errorf("describe replacement instance %s: %w", instanceID, err)
			}
			return "", fmt.Errorf("timed out waiting for data EBS volume on replacement instance %s", instanceID)
		}
	}
}

// ConfirmDeleteReplaced terminates the old EC2 instance and deletes the old EBS volume.
func (p *Provider) ConfirmDeleteReplaced(ctx context.Context, old hostprovider.HostRef) error {
	hostID := strings.TrimSpace(old.HostID)
	volumeID := strings.TrimSpace(old.VolumeID)
	if hostID == "" && volumeID == "" {
		return fmt.Errorf("old host ID or volume ID is required")
	}
	if p.ec2 == nil {
		return fmt.Errorf("ec2 client is not configured")
	}

	if hostID != "" {
		_, err := p.ec2.TerminateInstances(ctx, &ec2.TerminateInstancesInput{
			InstanceIds: []string{hostID},
		})
		if err != nil && !isAPIErrorCode(err, "InvalidInstanceID.NotFound") {
			return fmt.Errorf("terminate replaced ec2 instance: %w", err)
		}
	}

	if volumeID != "" {
		deleted, err := p.waitForVolumeDetached(ctx, volumeID)
		if err != nil {
			return err
		}
		if deleted {
			return nil
		}
		if _, err := p.ec2.DeleteVolume(ctx, &ec2.DeleteVolumeInput{
			VolumeId: awsclient.String(volumeID),
		}); err != nil && !isAPIErrorCode(err, "InvalidVolume.NotFound") {
			return fmt.Errorf("delete replaced ebs volume: %w", err)
		}
	}

	return nil
}

func (p *Provider) waitForVolumeDetached(ctx context.Context, volumeID string) (alreadyGone bool, err error) {
	deadline := time.Now().Add(p.pollTimeout)
	for {
		out, descErr := p.ec2.DescribeVolumes(ctx, &ec2.DescribeVolumesInput{
			VolumeIds: []string{volumeID},
		})
		if descErr != nil {
			if isAPIErrorCode(descErr, "InvalidVolume.NotFound") {
				return true, nil
			}
			if time.Now().After(deadline) {
				return false, fmt.Errorf("describe replaced ebs volume %s: %w", volumeID, descErr)
			}
		} else {
			if len(out.Volumes) == 0 {
				return true, nil
			}
			if out.Volumes[0].State != ec2types.VolumeStateInUse {
				return false, nil
			}
		}

		if time.Now().After(deadline) {
			return false, fmt.Errorf("timed out waiting for ebs volume %s to detach", volumeID)
		}

		timer := time.NewTimer(p.pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false, fmt.Errorf("wait for ebs volume %s to detach: %w", volumeID, ctx.Err())
		case <-timer.C:
		}
	}
}
