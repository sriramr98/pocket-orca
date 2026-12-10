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

const bytesPerGiB int64 = 1024 * 1024 * 1024

func normalizeSnapshotStatus(state ec2types.SnapshotState) string {
	switch state {
	case ec2types.SnapshotStateCompleted:
		return "created"
	case ec2types.SnapshotStatePending:
		return "waiting"
	case ec2types.SnapshotStateError:
		return "failed"
	default:
		trimmed := strings.ToLower(strings.TrimSpace(string(state)))
		if trimmed == "" {
			return "waiting"
		}
		return trimmed
	}
}

func snapshotToHostSnapshot(s ec2types.Snapshot) hostprovider.Snapshot {
	return hostprovider.Snapshot{
		ID:        awsclient.ToString(s.SnapshotId),
		Status:    normalizeSnapshotStatus(s.State),
		SizeBytes: int64(awsclient.ToInt32(s.VolumeSize)) * bytesPerGiB,
		CreatedAt: awsclient.ToTime(s.StartTime),
	}
}

// ListSnapshots returns all EBS snapshots for volumeID with normalized statuses.
func (p *Provider) ListSnapshots(ctx context.Context, volumeID string) ([]hostprovider.Snapshot, error) {
	trimmedVol := strings.TrimSpace(volumeID)
	if trimmedVol == "" {
		return nil, fmt.Errorf("orca host volume ID is required")
	}
	if p.ec2 == nil {
		return nil, fmt.Errorf("ec2 client is not configured")
	}

	var snapshots []hostprovider.Snapshot
	var nextToken *string
	for {
		out, err := p.ec2.DescribeSnapshots(ctx, &ec2.DescribeSnapshotsInput{
			OwnerIds: []string{"self"},
			Filters: []ec2types.Filter{
				{
					Name:   awsclient.String("volume-id"),
					Values: []string{trimmedVol},
				},
			},
			NextToken: nextToken,
		})
		if err != nil {
			return nil, fmt.Errorf("ec2 describe snapshots: %w", err)
		}
		for _, item := range out.Snapshots {
			snapshots = append(snapshots, snapshotToHostSnapshot(item))
		}
		if out.NextToken == nil || awsclient.ToString(out.NextToken) == "" {
			break
		}
		nextToken = out.NextToken
	}
	return snapshots, nil
}

// CreateSnapshot triggers an on-demand EBS snapshot for volumeID.
func (p *Provider) CreateSnapshot(ctx context.Context, volumeID string) (hostprovider.Snapshot, error) {
	trimmedVol := strings.TrimSpace(volumeID)
	if trimmedVol == "" {
		return hostprovider.Snapshot{}, fmt.Errorf("orca host volume ID is required")
	}
	if p.ec2 == nil {
		return hostprovider.Snapshot{}, fmt.Errorf("ec2 client is not configured")
	}

	input := &ec2.CreateSnapshotInput{
		VolumeId:    awsclient.String(trimmedVol),
		Description: awsclient.String("Hosted Orca Host State snapshot"),
	}
	if tags := installationTags(p.installationName, snapshotNameTag(p.installationName), "host-snapshot"); len(tags) > 0 {
		input.TagSpecifications = []ec2types.TagSpecification{
			{
				ResourceType: ec2types.ResourceTypeSnapshot,
				Tags:         tags,
			},
		}
	}

	out, err := p.ec2.CreateSnapshot(ctx, input)
	if err != nil {
		return hostprovider.Snapshot{}, fmt.Errorf("ec2 create snapshot: %w", err)
	}
	return hostprovider.Snapshot{
		ID:        awsclient.ToString(out.SnapshotId),
		Status:    normalizeSnapshotStatus(out.State),
		SizeBytes: int64(awsclient.ToInt32(out.VolumeSize)) * bytesPerGiB,
		CreatedAt: awsclient.ToTime(out.StartTime),
	}, nil
}

func snapshotNameTag(installationName string) string {
	if installationName == "" {
		return "orca-host-snapshot"
	}
	return installationName + "-host-snapshot"
}
