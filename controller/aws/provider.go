// Package aws implements the Host Provider, DynamoDB state store,
// SSM host helper, and Lambda Function URL adapter for AWS Installations.
package aws

import (
	"context"
	"errors"
	"strings"
	"time"

	awsclient "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/smithy-go"
	"github.com/hosted-orca/controller/hostprovider"
)

const (
	defaultDataDeviceName = "/dev/xvdf"
	defaultVolumeSizeGB   = 20
	defaultPollInterval   = 2 * time.Second
	defaultPollTimeout    = 120 * time.Second

	tagKeyInstallation = "HostedOrcaInstallation"
	tagKeyRole         = "HostedOrcaRole"
)

// EC2API defines the EC2 operations used by the AWS Host Provider.
type EC2API interface {
	DescribeInstances(ctx context.Context, params *ec2.DescribeInstancesInput, optFns ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error)
	StartInstances(ctx context.Context, params *ec2.StartInstancesInput, optFns ...func(*ec2.Options)) (*ec2.StartInstancesOutput, error)
	StopInstances(ctx context.Context, params *ec2.StopInstancesInput, optFns ...func(*ec2.Options)) (*ec2.StopInstancesOutput, error)
	TerminateInstances(ctx context.Context, params *ec2.TerminateInstancesInput, optFns ...func(*ec2.Options)) (*ec2.TerminateInstancesOutput, error)
	DescribeVolumes(ctx context.Context, params *ec2.DescribeVolumesInput, optFns ...func(*ec2.Options)) (*ec2.DescribeVolumesOutput, error)
	DeleteVolume(ctx context.Context, params *ec2.DeleteVolumeInput, optFns ...func(*ec2.Options)) (*ec2.DeleteVolumeOutput, error)
	DescribeSnapshots(ctx context.Context, params *ec2.DescribeSnapshotsInput, optFns ...func(*ec2.Options)) (*ec2.DescribeSnapshotsOutput, error)
	CreateSnapshot(ctx context.Context, params *ec2.CreateSnapshotInput, optFns ...func(*ec2.Options)) (*ec2.CreateSnapshotOutput, error)
	RunInstances(ctx context.Context, params *ec2.RunInstancesInput, optFns ...func(*ec2.Options)) (*ec2.RunInstancesOutput, error)
	CreateTags(ctx context.Context, params *ec2.CreateTagsInput, optFns ...func(*ec2.Options)) (*ec2.CreateTagsOutput, error)
}

// Config configures the AWS EC2/EBS Host Provider.
type Config struct {
	EC2              EC2API
	InstallationName string
	Region           string
	LaunchTemplateID string
	DataDeviceName   string
	VolumeSizeGB     int
	PollInterval     time.Duration
	PollTimeout      time.Duration
}

// Provider manages one EC2 and EBS Orca Host through the HostProvider contract.
type Provider struct {
	ec2              EC2API
	installationName string
	region           string
	launchTemplateID string
	dataDeviceName   string
	volumeSizeGB     int
	pollInterval     time.Duration
	pollTimeout      time.Duration
}

var _ hostprovider.HostProvider = (*Provider)(nil)

// NewProvider creates an AWS Host Provider from cfg.
func NewProvider(cfg Config) *Provider {
	deviceName := strings.TrimSpace(cfg.DataDeviceName)
	if deviceName == "" {
		deviceName = defaultDataDeviceName
	}
	volumeSizeGB := cfg.VolumeSizeGB
	if volumeSizeGB <= 0 {
		volumeSizeGB = defaultVolumeSizeGB
	}
	pollInterval := cfg.PollInterval
	if pollInterval <= 0 {
		pollInterval = defaultPollInterval
	}
	pollTimeout := cfg.PollTimeout
	if pollTimeout <= 0 {
		pollTimeout = defaultPollTimeout
	}

	return &Provider{
		ec2:              cfg.EC2,
		installationName: strings.TrimSpace(cfg.InstallationName),
		region:           strings.TrimSpace(cfg.Region),
		launchTemplateID: strings.TrimSpace(cfg.LaunchTemplateID),
		dataDeviceName:   deviceName,
		volumeSizeGB:     volumeSizeGB,
		pollInterval:     pollInterval,
		pollTimeout:      pollTimeout,
	}
}

func isAPIErrorCode(err error, codes ...string) bool {
	if err == nil {
		return false
	}
	var apiErr smithy.APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	code := apiErr.ErrorCode()
	for _, want := range codes {
		if code == want {
			return true
		}
	}
	return false
}

func installationTags(installationName, name, role string) []ec2types.Tag {
	var tags []ec2types.Tag
	if name != "" {
		tags = append(tags, ec2types.Tag{
			Key:   awsclient.String("Name"),
			Value: awsclient.String(name),
		})
	}
	if installationName != "" {
		tags = append(tags, ec2types.Tag{
			Key:   awsclient.String(tagKeyInstallation),
			Value: awsclient.String(installationName),
		})
	}
	if role != "" {
		tags = append(tags, ec2types.Tag{
			Key:   awsclient.String(tagKeyRole),
			Value: awsclient.String(role),
		})
	}
	return tags
}
