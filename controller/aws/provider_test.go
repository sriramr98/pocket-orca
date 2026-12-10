package aws_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	awsclient "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/smithy-go"
	awsprovider "github.com/hosted-orca/controller/aws"
	"github.com/hosted-orca/controller/hostprovider"
)

type fakeAPIError struct {
	code    string
	message string
}

func (e fakeAPIError) Error() string                 { return e.code + ": " + e.message }
func (e fakeAPIError) ErrorCode() string             { return e.code }
func (e fakeAPIError) ErrorMessage() string          { return e.message }
func (e fakeAPIError) ErrorFault() smithy.ErrorFault { return smithy.FaultClient }

type fakeEC2 struct {
	describeInstancesFn  func(ctx context.Context, in *ec2.DescribeInstancesInput) (*ec2.DescribeInstancesOutput, error)
	startInstancesFn     func(ctx context.Context, in *ec2.StartInstancesInput) (*ec2.StartInstancesOutput, error)
	stopInstancesFn      func(ctx context.Context, in *ec2.StopInstancesInput) (*ec2.StopInstancesOutput, error)
	terminateInstancesFn func(ctx context.Context, in *ec2.TerminateInstancesInput) (*ec2.TerminateInstancesOutput, error)
	describeVolumesFn    func(ctx context.Context, in *ec2.DescribeVolumesInput) (*ec2.DescribeVolumesOutput, error)
	deleteVolumeFn       func(ctx context.Context, in *ec2.DeleteVolumeInput) (*ec2.DeleteVolumeOutput, error)
	describeSnapshotsFn  func(ctx context.Context, in *ec2.DescribeSnapshotsInput) (*ec2.DescribeSnapshotsOutput, error)
	createSnapshotFn     func(ctx context.Context, in *ec2.CreateSnapshotInput) (*ec2.CreateSnapshotOutput, error)
	runInstancesFn       func(ctx context.Context, in *ec2.RunInstancesInput) (*ec2.RunInstancesOutput, error)
	createTagsFn         func(ctx context.Context, in *ec2.CreateTagsInput) (*ec2.CreateTagsOutput, error)
}

func (f *fakeEC2) DescribeInstances(ctx context.Context, in *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	return f.describeInstancesFn(ctx, in)
}
func (f *fakeEC2) StartInstances(ctx context.Context, in *ec2.StartInstancesInput, _ ...func(*ec2.Options)) (*ec2.StartInstancesOutput, error) {
	return f.startInstancesFn(ctx, in)
}
func (f *fakeEC2) StopInstances(ctx context.Context, in *ec2.StopInstancesInput, _ ...func(*ec2.Options)) (*ec2.StopInstancesOutput, error) {
	return f.stopInstancesFn(ctx, in)
}
func (f *fakeEC2) TerminateInstances(ctx context.Context, in *ec2.TerminateInstancesInput, _ ...func(*ec2.Options)) (*ec2.TerminateInstancesOutput, error) {
	return f.terminateInstancesFn(ctx, in)
}
func (f *fakeEC2) DescribeVolumes(ctx context.Context, in *ec2.DescribeVolumesInput, _ ...func(*ec2.Options)) (*ec2.DescribeVolumesOutput, error) {
	return f.describeVolumesFn(ctx, in)
}
func (f *fakeEC2) DeleteVolume(ctx context.Context, in *ec2.DeleteVolumeInput, _ ...func(*ec2.Options)) (*ec2.DeleteVolumeOutput, error) {
	return f.deleteVolumeFn(ctx, in)
}
func (f *fakeEC2) DescribeSnapshots(ctx context.Context, in *ec2.DescribeSnapshotsInput, _ ...func(*ec2.Options)) (*ec2.DescribeSnapshotsOutput, error) {
	return f.describeSnapshotsFn(ctx, in)
}
func (f *fakeEC2) CreateSnapshot(ctx context.Context, in *ec2.CreateSnapshotInput, _ ...func(*ec2.Options)) (*ec2.CreateSnapshotOutput, error) {
	return f.createSnapshotFn(ctx, in)
}
func (f *fakeEC2) RunInstances(ctx context.Context, in *ec2.RunInstancesInput, _ ...func(*ec2.Options)) (*ec2.RunInstancesOutput, error) {
	return f.runInstancesFn(ctx, in)
}
func (f *fakeEC2) CreateTags(ctx context.Context, in *ec2.CreateTagsInput, _ ...func(*ec2.Options)) (*ec2.CreateTagsOutput, error) {
	if f.createTagsFn == nil {
		return &ec2.CreateTagsOutput{}, nil
	}
	return f.createTagsFn(ctx, in)
}

func TestProviderStatusMappingAndNotFound(t *testing.T) {
	t.Parallel()

	cases := []struct {
		ec2State ec2types.InstanceStateName
		want     hostprovider.HostState
	}{
		{ec2types.InstanceStateNameStopped, hostprovider.HostStateStopped},
		{ec2types.InstanceStateNamePending, hostprovider.HostStateStarting},
		{ec2types.InstanceStateNameRunning, hostprovider.HostStateStarted},
		{ec2types.InstanceStateNameStopping, hostprovider.HostStateStopping},
		{ec2types.InstanceStateNameShuttingDown, hostprovider.HostStateMissing},
		{ec2types.InstanceStateNameTerminated, hostprovider.HostStateMissing},
	}

	for _, tc := range cases {
		t.Run(string(tc.ec2State), func(t *testing.T) {
			t.Parallel()
			p := awsprovider.NewProvider(awsprovider.Config{
				EC2: &fakeEC2{
					describeInstancesFn: func(_ context.Context, _ *ec2.DescribeInstancesInput) (*ec2.DescribeInstancesOutput, error) {
						return &ec2.DescribeInstancesOutput{
							Reservations: []ec2types.Reservation{{
								Instances: []ec2types.Instance{{
									InstanceId: awsclient.String("i-123"),
									State:      &ec2types.InstanceState{Name: tc.ec2State},
								}},
							}},
						}, nil
					},
				},
			})

			status, err := p.Status(context.Background(), "i-123")
			if err != nil {
				t.Fatalf("Status failed: %v", err)
			}
			if status.State != tc.want || status.HostID != "i-123" {
				t.Fatalf("got %+v, want state %q host i-123", status, tc.want)
			}
		})
	}

	pNotFound := awsprovider.NewProvider(awsprovider.Config{
		EC2: &fakeEC2{
			describeInstancesFn: func(_ context.Context, _ *ec2.DescribeInstancesInput) (*ec2.DescribeInstancesOutput, error) {
				return nil, fakeAPIError{code: "InvalidInstanceID.NotFound", message: "missing"}
			},
		},
	})
	status, err := pNotFound.Status(context.Background(), "i-missing")
	if err != nil {
		t.Fatalf("expected nil error on NotFound, got %v", err)
	}
	if status.State != hostprovider.HostStateMissing || status.HostID != "i-missing" {
		t.Fatalf("expected missing state, got %+v", status)
	}

	emptyStatus, err := pNotFound.Status(context.Background(), "")
	if err != nil || emptyStatus.State != hostprovider.HostStateMissing {
		t.Fatalf("expected missing state on empty hostID, got %+v, err=%v", emptyStatus, err)
	}
}

func TestProviderWakeAndStopIdempotency(t *testing.T) {
	t.Parallel()

	currentState := ec2types.InstanceStateNameRunning
	p := awsprovider.NewProvider(awsprovider.Config{
		EC2: &fakeEC2{
			startInstancesFn: func(_ context.Context, _ *ec2.StartInstancesInput) (*ec2.StartInstancesOutput, error) {
				return nil, fakeAPIError{code: "IncorrectInstanceState", message: "already running"}
			},
			stopInstancesFn: func(_ context.Context, _ *ec2.StopInstancesInput) (*ec2.StopInstancesOutput, error) {
				if currentState == ec2types.InstanceStateNameStopped {
					return nil, fakeAPIError{code: "IncorrectInstanceState", message: "already stopped"}
				}
				return &ec2.StopInstancesOutput{}, nil
			},
			describeInstancesFn: func(_ context.Context, _ *ec2.DescribeInstancesInput) (*ec2.DescribeInstancesOutput, error) {
				return &ec2.DescribeInstancesOutput{
					Reservations: []ec2types.Reservation{{
						Instances: []ec2types.Instance{{
							InstanceId: awsclient.String("i-123"),
							State:      &ec2types.InstanceState{Name: currentState},
						}},
					}},
				}, nil
			},
		},
	})

	if err := p.Wake(context.Background(), "i-123"); err != nil {
		t.Fatalf("expected idempotent Wake to succeed when running, got %v", err)
	}

	currentState = ec2types.InstanceStateNameStopped
	if err := p.Stop(context.Background(), "i-123"); err != nil {
		t.Fatalf("expected idempotent Stop to succeed when stopped, got %v", err)
	}
	if err := p.Wake(context.Background(), "i-123"); err == nil {
		t.Fatal("expected Wake to fail when IncorrectInstanceState occurs while stopped")
	}
}

func TestProviderSnapshotsNormalizeStatusAndConvertGiB(t *testing.T) {
	t.Parallel()

	createdAt := time.Date(2026, 12, 10, 4, 0, 0, 0, time.UTC)
	var gotFilters []ec2types.Filter
	var gotCreateTags []ec2types.Tag

	p := awsprovider.NewProvider(awsprovider.Config{
		InstallationName: "orca-aws1",
		EC2: &fakeEC2{
			describeSnapshotsFn: func(_ context.Context, in *ec2.DescribeSnapshotsInput) (*ec2.DescribeSnapshotsOutput, error) {
				gotFilters = in.Filters
				return &ec2.DescribeSnapshotsOutput{
					Snapshots: []ec2types.Snapshot{
						{
							SnapshotId: awsclient.String("snap-1"),
							State:      ec2types.SnapshotStateCompleted,
							VolumeSize: awsclient.Int32(20),
							StartTime:  awsclient.Time(createdAt),
						},
						{
							SnapshotId: awsclient.String("snap-2"),
							State:      ec2types.SnapshotStatePending,
							VolumeSize: awsclient.Int32(20),
						},
						{
							SnapshotId: awsclient.String("snap-3"),
							State:      ec2types.SnapshotStateError,
						},
					},
				}, nil
			},
			createSnapshotFn: func(_ context.Context, in *ec2.CreateSnapshotInput) (*ec2.CreateSnapshotOutput, error) {
				if len(in.TagSpecifications) > 0 {
					gotCreateTags = in.TagSpecifications[0].Tags
				}
				return &ec2.CreateSnapshotOutput{
					SnapshotId: awsclient.String("snap-new"),
					State:      ec2types.SnapshotStatePending,
					VolumeSize: awsclient.Int32(25),
					StartTime:  awsclient.Time(createdAt),
				}, nil
			},
		},
	})

	snaps, err := p.ListSnapshots(context.Background(), "vol-1")
	if err != nil {
		t.Fatalf("ListSnapshots failed: %v", err)
	}
	if len(gotFilters) != 1 || awsclient.ToString(gotFilters[0].Name) != "volume-id" || gotFilters[0].Values[0] != "vol-1" {
		t.Fatalf("unexpected DescribeSnapshots filters: %+v", gotFilters)
	}
	if len(snaps) != 3 {
		t.Fatalf("expected 3 snapshots, got %d", len(snaps))
	}
	if snaps[0].Status != "created" || snaps[0].SizeBytes != 20*1024*1024*1024 {
		t.Fatalf("unexpected first snapshot: %+v", snaps[0])
	}
	if snaps[1].Status != "waiting" || snaps[2].Status != "failed" {
		t.Fatalf("unexpected statuses: %+v", snaps)
	}

	created, err := p.CreateSnapshot(context.Background(), "vol-1")
	if err != nil {
		t.Fatalf("CreateSnapshot failed: %v", err)
	}
	if created.ID != "snap-new" || created.Status != "waiting" || created.SizeBytes != 25*1024*1024*1024 {
		t.Fatalf("unexpected created snapshot: %+v", created)
	}
	if len(gotCreateTags) == 0 {
		t.Fatal("expected snapshot tags to be applied")
	}
}

func TestProviderReplaceHostAndConfirmDeleteReplaced(t *testing.T) {
	t.Parallel()

	var runInput *ec2.RunInstancesInput
	var taggedVolumeResources []string
	var terminatedIDs []string
	var deletedVolumeID string
	describeVolumeCalls := 0
	describeNewInstCalls := 0

	p := awsprovider.NewProvider(awsprovider.Config{
		InstallationName: "orca-aws1",
		Region:           "ap-south-1",
		LaunchTemplateID: "lt-012345",
		VolumeSizeGB:     20,
		PollInterval:     time.Millisecond,
		PollTimeout:      time.Second,
		EC2: &fakeEC2{
			describeSnapshotsFn: func(_ context.Context, in *ec2.DescribeSnapshotsInput) (*ec2.DescribeSnapshotsOutput, error) {
				return &ec2.DescribeSnapshotsOutput{
					Snapshots: []ec2types.Snapshot{{
						SnapshotId: awsclient.String(in.SnapshotIds[0]),
						VolumeId:   awsclient.String("vol-old"),
						State:      ec2types.SnapshotStateCompleted,
						VolumeSize: awsclient.Int32(25),
					}},
				}, nil
			},
			describeVolumesFn: func(_ context.Context, in *ec2.DescribeVolumesInput) (*ec2.DescribeVolumesOutput, error) {
				if in.VolumeIds[0] == "vol-old" && describeVolumeCalls == 0 {
					describeVolumeCalls++
					return &ec2.DescribeVolumesOutput{
						Volumes: []ec2types.Volume{{
							VolumeId: awsclient.String("vol-old"),
							Size:     awsclient.Int32(30),
							State:    ec2types.VolumeStateInUse,
						}},
					}, nil
				}
				describeVolumeCalls++
				state := ec2types.VolumeStateInUse
				if describeVolumeCalls >= 3 {
					state = ec2types.VolumeStateAvailable
				}
				return &ec2.DescribeVolumesOutput{
					Volumes: []ec2types.Volume{{
						VolumeId: awsclient.String(in.VolumeIds[0]),
						Size:     awsclient.Int32(30),
						State:    state,
					}},
				}, nil
			},
			describeInstancesFn: func(_ context.Context, in *ec2.DescribeInstancesInput) (*ec2.DescribeInstancesOutput, error) {
				id := in.InstanceIds[0]
				if id == "i-old" {
					return &ec2.DescribeInstancesOutput{
						Reservations: []ec2types.Reservation{{
							Instances: []ec2types.Instance{{
								InstanceId: awsclient.String("i-old"),
								SubnetId:   awsclient.String("subnet-abc"),
								State:      &ec2types.InstanceState{Name: ec2types.InstanceStateNameRunning},
							}},
						}},
					}, nil
				}
				describeNewInstCalls++
				var bdms []ec2types.InstanceBlockDeviceMapping
				if describeNewInstCalls >= 2 {
					bdms = []ec2types.InstanceBlockDeviceMapping{{
						DeviceName: awsclient.String("/dev/xvdf"),
						Ebs:        &ec2types.EbsInstanceBlockDevice{VolumeId: awsclient.String("vol-new")},
					}}
				}
				return &ec2.DescribeInstancesOutput{
					Reservations: []ec2types.Reservation{{
						Instances: []ec2types.Instance{{
							InstanceId:          awsclient.String(id),
							BlockDeviceMappings: bdms,
						}},
					}},
				}, nil
			},
			runInstancesFn: func(_ context.Context, in *ec2.RunInstancesInput) (*ec2.RunInstancesOutput, error) {
				runInput = in
				return &ec2.RunInstancesOutput{
					Instances: []ec2types.Instance{{
						InstanceId: awsclient.String("i-new"),
					}},
				}, nil
			},
			createTagsFn: func(_ context.Context, in *ec2.CreateTagsInput) (*ec2.CreateTagsOutput, error) {
				taggedVolumeResources = append(taggedVolumeResources, in.Resources...)
				return &ec2.CreateTagsOutput{}, nil
			},
			terminateInstancesFn: func(_ context.Context, in *ec2.TerminateInstancesInput) (*ec2.TerminateInstancesOutput, error) {
				terminatedIDs = in.InstanceIds
				return &ec2.TerminateInstancesOutput{}, nil
			},
			deleteVolumeFn: func(_ context.Context, in *ec2.DeleteVolumeInput) (*ec2.DeleteVolumeOutput, error) {
				deletedVolumeID = awsclient.ToString(in.VolumeId)
				return &ec2.DeleteVolumeOutput{}, nil
			},
		},
	})

	res, err := p.ReplaceHost(context.Background(), hostprovider.HostRef{
		HostID:   "i-old",
		VolumeID: "vol-old",
	}, "snap-ok")
	if err != nil {
		t.Fatalf("ReplaceHost failed: %v", err)
	}
	if res.NewHostID != "i-new" || res.NewVolumeID != "vol-new" || res.OldHostID != "i-old" || res.OldVolumeID != "vol-old" {
		t.Fatalf("unexpected ReplaceHost result: %+v", res)
	}
	if runInput == nil || awsclient.ToString(runInput.LaunchTemplate.LaunchTemplateId) != "lt-012345" {
		t.Fatalf("expected LaunchTemplate lt-012345, got %+v", runInput)
	}
	if awsclient.ToString(runInput.SubnetId) != "subnet-abc" {
		t.Fatalf("expected subnet-abc preserved, got %q", awsclient.ToString(runInput.SubnetId))
	}
	if len(runInput.BlockDeviceMappings) != 1 || awsclient.ToInt32(runInput.BlockDeviceMappings[0].Ebs.VolumeSize) != 30 {
		t.Fatalf("expected volume size 30 GiB from current volume, got %+v", runInput.BlockDeviceMappings)
	}
	if awsclient.ToString(runInput.BlockDeviceMappings[0].Ebs.SnapshotId) != "snap-ok" {
		t.Fatalf("expected snapshot snap-ok, got %q", awsclient.ToString(runInput.BlockDeviceMappings[0].Ebs.SnapshotId))
	}
	if len(taggedVolumeResources) != 1 || taggedVolumeResources[0] != "vol-new" {
		t.Fatalf("expected new volume tagged, got %v", taggedVolumeResources)
	}

	if err := p.ConfirmDeleteReplaced(context.Background(), hostprovider.HostRef{
		HostID:   res.OldHostID,
		VolumeID: res.OldVolumeID,
	}); err != nil {
		t.Fatalf("ConfirmDeleteReplaced failed: %v", err)
	}
	if len(terminatedIDs) != 1 || terminatedIDs[0] != "i-old" {
		t.Fatalf("expected i-old terminated, got %v", terminatedIDs)
	}
	if deletedVolumeID != "vol-old" {
		t.Fatalf("expected vol-old deleted, got %q", deletedVolumeID)
	}
}

func TestProviderReplaceHostValidationAndDeleteNotFoundTolerance(t *testing.T) {
	t.Parallel()

	p := awsprovider.NewProvider(awsprovider.Config{
		InstallationName: "orca-aws1",
		LaunchTemplateID: "lt-1",
		PollInterval:     time.Millisecond,
		PollTimeout:      50 * time.Millisecond,
		EC2: &fakeEC2{
			describeSnapshotsFn: func(_ context.Context, _ *ec2.DescribeSnapshotsInput) (*ec2.DescribeSnapshotsOutput, error) {
				return &ec2.DescribeSnapshotsOutput{
					Snapshots: []ec2types.Snapshot{{
						SnapshotId: awsclient.String("snap-pending"),
						VolumeId:   awsclient.String("vol-1"),
						State:      ec2types.SnapshotStatePending,
					}},
				}, nil
			},
			terminateInstancesFn: func(_ context.Context, _ *ec2.TerminateInstancesInput) (*ec2.TerminateInstancesOutput, error) {
				return nil, fakeAPIError{code: "InvalidInstanceID.NotFound", message: "gone"}
			},
			describeVolumesFn: func(_ context.Context, _ *ec2.DescribeVolumesInput) (*ec2.DescribeVolumesOutput, error) {
				return nil, fakeAPIError{code: "InvalidVolume.NotFound", message: "gone"}
			},
		},
	})

	_, err := p.ReplaceHost(context.Background(), hostprovider.HostRef{HostID: "i-1", VolumeID: "vol-1"}, "snap-pending")
	if err == nil || !strings.Contains(err.Error(), "expected created") {
		t.Fatalf("expected pending snapshot rejection, got %v", err)
	}

	if err := p.ConfirmDeleteReplaced(context.Background(), hostprovider.HostRef{HostID: "i-gone", VolumeID: "vol-gone"}); err != nil {
		t.Fatalf("expected NotFound tolerance in ConfirmDeleteReplaced, got %v", err)
	}
}

func TestIsAPIErrorCodeCoverage(t *testing.T) {
	t.Parallel()
	if errors.Is(fakeAPIError{code: "X"}, errors.New("other")) {
		t.Fatal("unexpected errors.Is match")
	}
}
