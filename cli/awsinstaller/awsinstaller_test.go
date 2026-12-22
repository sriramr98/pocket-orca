package awsinstaller

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	awsclient "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go"
	"github.com/hosted-orca/cli/installer"
	"github.com/hosted-orca/cli/manifest"
)

type fakeBuildRunner struct {
	lastSpec installer.CommandSpec
}

func (f *fakeBuildRunner) Run(_ context.Context, spec installer.CommandSpec) (string, string, error) {
	f.lastSpec = spec
	for i := 0; i+1 < len(spec.Args); i++ {
		if spec.Args[i] == "-o" {
			if err := os.WriteFile(spec.Args[i+1], []byte("compiled-bootstrap"), 0o644); err != nil {
				return "", "", err
			}
			break
		}
	}
	return "", "", nil
}

type fakeAPIError struct {
	code    string
	message string
}

func (e fakeAPIError) Error() string                 { return e.code + ": " + e.message }
func (e fakeAPIError) ErrorCode() string             { return e.code }
func (e fakeAPIError) ErrorMessage() string          { return e.message }
func (e fakeAPIError) ErrorFault() smithy.ErrorFault { return smithy.FaultClient }

type fakeSTS struct {
	account string
}

func (f *fakeSTS) GetCallerIdentity(_ context.Context, _ *sts.GetCallerIdentityInput, _ ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error) {
	return &sts.GetCallerIdentityOutput{Account: awsString(f.account)}, nil
}

type fakeIAM struct {
	roles            map[string]string
	inlinePolicies   map[string][]string
	attachedPolicies map[string][]string
	profiles         map[string][]string
	deletedOrder     *[]string
}

func newFakeIAM(order *[]string) *fakeIAM {
	return &fakeIAM{
		roles:            map[string]string{},
		inlinePolicies:   map[string][]string{},
		attachedPolicies: map[string][]string{},
		profiles:         map[string][]string{},
		deletedOrder:     order,
	}
}

func (f *fakeIAM) GetRole(_ context.Context, in *iam.GetRoleInput, _ ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
	name := awsclient.ToString(in.RoleName)
	arn, ok := f.roles[name]
	if !ok {
		return nil, fakeAPIError{code: "NoSuchEntity", message: "missing"}
	}
	return &iam.GetRoleOutput{Role: &iamtypes.Role{RoleName: awsString(name), Arn: awsString(arn)}}, nil
}

func (f *fakeIAM) CreateRole(_ context.Context, in *iam.CreateRoleInput, _ ...func(*iam.Options)) (*iam.CreateRoleOutput, error) {
	name := awsclient.ToString(in.RoleName)
	arn := "arn:aws:iam::123456789012:role/" + name
	f.roles[name] = arn
	return &iam.CreateRoleOutput{Role: &iamtypes.Role{RoleName: awsString(name), Arn: awsString(arn)}}, nil
}

func (f *fakeIAM) PutRolePolicy(_ context.Context, in *iam.PutRolePolicyInput, _ ...func(*iam.Options)) (*iam.PutRolePolicyOutput, error) {
	role := awsclient.ToString(in.RoleName)
	f.inlinePolicies[role] = append(f.inlinePolicies[role], awsclient.ToString(in.PolicyName))
	return &iam.PutRolePolicyOutput{}, nil
}

func (f *fakeIAM) DeleteRolePolicy(_ context.Context, in *iam.DeleteRolePolicyInput, _ ...func(*iam.Options)) (*iam.DeleteRolePolicyOutput, error) {
	if f.deletedOrder != nil {
		*f.deletedOrder = append(*f.deletedOrder, "iam:policy:"+awsclient.ToString(in.RoleName))
	}
	return &iam.DeleteRolePolicyOutput{}, nil
}

func (f *fakeIAM) ListRolePolicies(_ context.Context, in *iam.ListRolePoliciesInput, _ ...func(*iam.Options)) (*iam.ListRolePoliciesOutput, error) {
	role := awsclient.ToString(in.RoleName)
	if _, ok := f.roles[role]; !ok {
		return nil, fakeAPIError{code: "NoSuchEntity", message: "missing"}
	}
	return &iam.ListRolePoliciesOutput{PolicyNames: f.inlinePolicies[role]}, nil
}

func (f *fakeIAM) AttachRolePolicy(_ context.Context, in *iam.AttachRolePolicyInput, _ ...func(*iam.Options)) (*iam.AttachRolePolicyOutput, error) {
	role := awsclient.ToString(in.RoleName)
	f.attachedPolicies[role] = append(f.attachedPolicies[role], awsclient.ToString(in.PolicyArn))
	return &iam.AttachRolePolicyOutput{}, nil
}

func (f *fakeIAM) DetachRolePolicy(_ context.Context, in *iam.DetachRolePolicyInput, _ ...func(*iam.Options)) (*iam.DetachRolePolicyOutput, error) {
	if f.deletedOrder != nil {
		*f.deletedOrder = append(*f.deletedOrder, "iam:detach:"+awsclient.ToString(in.RoleName))
	}
	return &iam.DetachRolePolicyOutput{}, nil
}

func (f *fakeIAM) ListAttachedRolePolicies(_ context.Context, in *iam.ListAttachedRolePoliciesInput, _ ...func(*iam.Options)) (*iam.ListAttachedRolePoliciesOutput, error) {
	role := awsclient.ToString(in.RoleName)
	var out []iamtypes.AttachedPolicy
	for _, arn := range f.attachedPolicies[role] {
		out = append(out, iamtypes.AttachedPolicy{PolicyArn: awsString(arn), PolicyName: awsString("policy")})
	}
	return &iam.ListAttachedRolePoliciesOutput{AttachedPolicies: out}, nil
}

func (f *fakeIAM) DeleteRole(_ context.Context, in *iam.DeleteRoleInput, _ ...func(*iam.Options)) (*iam.DeleteRoleOutput, error) {
	name := awsclient.ToString(in.RoleName)
	if _, ok := f.roles[name]; !ok {
		return nil, fakeAPIError{code: "NoSuchEntity", message: "missing"}
	}
	delete(f.roles, name)
	if f.deletedOrder != nil {
		*f.deletedOrder = append(*f.deletedOrder, "iam:role:"+name)
	}
	return &iam.DeleteRoleOutput{}, nil
}

func (f *fakeIAM) GetInstanceProfile(_ context.Context, in *iam.GetInstanceProfileInput, _ ...func(*iam.Options)) (*iam.GetInstanceProfileOutput, error) {
	name := awsclient.ToString(in.InstanceProfileName)
	roles, ok := f.profiles[name]
	if !ok {
		return nil, fakeAPIError{code: "NoSuchEntity", message: "missing"}
	}
	var outRoles []iamtypes.Role
	for _, r := range roles {
		outRoles = append(outRoles, iamtypes.Role{RoleName: awsString(r)})
	}
	return &iam.GetInstanceProfileOutput{
		InstanceProfile: &iamtypes.InstanceProfile{
			InstanceProfileName: awsString(name),
			Roles:               outRoles,
		},
	}, nil
}

func (f *fakeIAM) CreateInstanceProfile(_ context.Context, in *iam.CreateInstanceProfileInput, _ ...func(*iam.Options)) (*iam.CreateInstanceProfileOutput, error) {
	name := awsclient.ToString(in.InstanceProfileName)
	f.profiles[name] = nil
	return &iam.CreateInstanceProfileOutput{}, nil
}

func (f *fakeIAM) AddRoleToInstanceProfile(_ context.Context, in *iam.AddRoleToInstanceProfileInput, _ ...func(*iam.Options)) (*iam.AddRoleToInstanceProfileOutput, error) {
	p := awsclient.ToString(in.InstanceProfileName)
	f.profiles[p] = append(f.profiles[p], awsclient.ToString(in.RoleName))
	return &iam.AddRoleToInstanceProfileOutput{}, nil
}

func (f *fakeIAM) RemoveRoleFromInstanceProfile(_ context.Context, in *iam.RemoveRoleFromInstanceProfileInput, _ ...func(*iam.Options)) (*iam.RemoveRoleFromInstanceProfileOutput, error) {
	p := awsclient.ToString(in.InstanceProfileName)
	f.profiles[p] = nil
	if f.deletedOrder != nil {
		*f.deletedOrder = append(*f.deletedOrder, "iam:remove-profile-role:"+p)
	}
	return &iam.RemoveRoleFromInstanceProfileOutput{}, nil
}

func (f *fakeIAM) DeleteInstanceProfile(_ context.Context, in *iam.DeleteInstanceProfileInput, _ ...func(*iam.Options)) (*iam.DeleteInstanceProfileOutput, error) {
	p := awsclient.ToString(in.InstanceProfileName)
	if _, ok := f.profiles[p]; !ok {
		return nil, fakeAPIError{code: "NoSuchEntity", message: "missing"}
	}
	delete(f.profiles, p)
	if f.deletedOrder != nil {
		*f.deletedOrder = append(*f.deletedOrder, "iam:profile:"+p)
	}
	return &iam.DeleteInstanceProfileOutput{}, nil
}

func (f *fakeIAM) SimulatePrincipalPolicy(_ context.Context, in *iam.SimulatePrincipalPolicyInput, _ ...func(*iam.Options)) (*iam.SimulatePrincipalPolicyOutput, error) {
	var results []iamtypes.EvaluationResult
	for _, action := range in.ActionNames {
		actionCopy := action
		results = append(results, iamtypes.EvaluationResult{
			EvalActionName: &actionCopy,
			EvalDecision:   iamtypes.PolicyEvaluationDecisionTypeAllowed,
		})
	}
	return &iam.SimulatePrincipalPolicyOutput{EvaluationResults: results}, nil
}

func (f *fakeIAM) GetUser(_ context.Context, in *iam.GetUserInput, _ ...func(*iam.Options)) (*iam.GetUserOutput, error) {
	return nil, fakeAPIError{code: "NoSuchEntity", message: "missing " + awsclient.ToString(in.UserName)}
}

func (f *fakeIAM) CreateUser(_ context.Context, in *iam.CreateUserInput, _ ...func(*iam.Options)) (*iam.CreateUserOutput, error) {
	name := awsclient.ToString(in.UserName)
	return &iam.CreateUserOutput{User: &iamtypes.User{UserName: awsString(name), Arn: awsString("arn:aws:iam::123456789012:user/" + name)}}, nil
}

func (f *fakeIAM) GetPolicy(_ context.Context, _ *iam.GetPolicyInput, _ ...func(*iam.Options)) (*iam.GetPolicyOutput, error) {
	return nil, fakeAPIError{code: "NoSuchEntity", message: "missing"}
}

func (f *fakeIAM) CreatePolicy(_ context.Context, in *iam.CreatePolicyInput, _ ...func(*iam.Options)) (*iam.CreatePolicyOutput, error) {
	name := awsclient.ToString(in.PolicyName)
	return &iam.CreatePolicyOutput{Policy: &iamtypes.Policy{PolicyName: awsString(name), Arn: awsString("arn:aws:iam::123456789012:policy/" + name)}}, nil
}

func (f *fakeIAM) ListPolicyVersions(_ context.Context, _ *iam.ListPolicyVersionsInput, _ ...func(*iam.Options)) (*iam.ListPolicyVersionsOutput, error) {
	return &iam.ListPolicyVersionsOutput{}, nil
}

func (f *fakeIAM) CreatePolicyVersion(_ context.Context, _ *iam.CreatePolicyVersionInput, _ ...func(*iam.Options)) (*iam.CreatePolicyVersionOutput, error) {
	return &iam.CreatePolicyVersionOutput{}, nil
}

func (f *fakeIAM) DeletePolicyVersion(_ context.Context, _ *iam.DeletePolicyVersionInput, _ ...func(*iam.Options)) (*iam.DeletePolicyVersionOutput, error) {
	return &iam.DeletePolicyVersionOutput{}, nil
}

func (f *fakeIAM) AttachUserPolicy(_ context.Context, _ *iam.AttachUserPolicyInput, _ ...func(*iam.Options)) (*iam.AttachUserPolicyOutput, error) {
	return &iam.AttachUserPolicyOutput{}, nil
}

func (f *fakeIAM) ListAccessKeys(_ context.Context, _ *iam.ListAccessKeysInput, _ ...func(*iam.Options)) (*iam.ListAccessKeysOutput, error) {
	return &iam.ListAccessKeysOutput{}, nil
}

func (f *fakeIAM) CreateAccessKey(_ context.Context, in *iam.CreateAccessKeyInput, _ ...func(*iam.Options)) (*iam.CreateAccessKeyOutput, error) {
	name := awsclient.ToString(in.UserName)
	return &iam.CreateAccessKeyOutput{
		AccessKey: &iamtypes.AccessKey{
			UserName:        awsString(name),
			AccessKeyId:     awsString("AKIATESTEXAMPLE12345"),
			SecretAccessKey: awsString("secret-test-value"),
		},
	}, nil
}

type fakeDynamo struct {
	tables       map[string]bool
	deletedOrder *[]string
}

func (f *fakeDynamo) DescribeTable(_ context.Context, in *dynamodb.DescribeTableInput, _ ...func(*dynamodb.Options)) (*dynamodb.DescribeTableOutput, error) {
	name := awsclient.ToString(in.TableName)
	if !f.tables[name] {
		return nil, fakeAPIError{code: "ResourceNotFoundException", message: "missing"}
	}
	return &dynamodb.DescribeTableOutput{
		Table: &ddbtypes.TableDescription{
			TableName:   awsString(name),
			TableStatus: ddbtypes.TableStatusActive,
		},
	}, nil
}

func (f *fakeDynamo) CreateTable(_ context.Context, in *dynamodb.CreateTableInput, _ ...func(*dynamodb.Options)) (*dynamodb.CreateTableOutput, error) {
	f.tables[awsclient.ToString(in.TableName)] = true
	return &dynamodb.CreateTableOutput{}, nil
}

func (f *fakeDynamo) DeleteTable(_ context.Context, in *dynamodb.DeleteTableInput, _ ...func(*dynamodb.Options)) (*dynamodb.DeleteTableOutput, error) {
	name := awsclient.ToString(in.TableName)
	if !f.tables[name] {
		return nil, fakeAPIError{code: "ResourceNotFoundException", message: "missing"}
	}
	delete(f.tables, name)
	if f.deletedOrder != nil {
		*f.deletedOrder = append(*f.deletedOrder, "dynamodb:"+name)
	}
	return &dynamodb.DeleteTableOutput{}, nil
}

type fakeEC2 struct {
	sgID             string
	ltID             string
	ltVersions       int
	instanceID       string
	instanceState    ec2types.InstanceStateName
	volumeID         string
	volumeState      ec2types.VolumeState
	runInstancesCall int
	lastUserData     string
	deletedOrder     *[]string
}

func (f *fakeEC2) DescribeVpcs(_ context.Context, _ *ec2.DescribeVpcsInput, _ ...func(*ec2.Options)) (*ec2.DescribeVpcsOutput, error) {
	return &ec2.DescribeVpcsOutput{Vpcs: []ec2types.Vpc{{VpcId: awsString("vpc-default")}}}, nil
}

func (f *fakeEC2) DescribeSecurityGroups(_ context.Context, _ *ec2.DescribeSecurityGroupsInput, _ ...func(*ec2.Options)) (*ec2.DescribeSecurityGroupsOutput, error) {
	if f.sgID == "" {
		return &ec2.DescribeSecurityGroupsOutput{}, nil
	}
	return &ec2.DescribeSecurityGroupsOutput{
		SecurityGroups: []ec2types.SecurityGroup{{GroupId: awsString(f.sgID)}},
	}, nil
}

func (f *fakeEC2) CreateSecurityGroup(_ context.Context, _ *ec2.CreateSecurityGroupInput, _ ...func(*ec2.Options)) (*ec2.CreateSecurityGroupOutput, error) {
	f.sgID = "sg-001"
	return &ec2.CreateSecurityGroupOutput{GroupId: awsString(f.sgID)}, nil
}

func (f *fakeEC2) DeleteSecurityGroup(_ context.Context, in *ec2.DeleteSecurityGroupInput, _ ...func(*ec2.Options)) (*ec2.DeleteSecurityGroupOutput, error) {
	if f.sgID == "" {
		return nil, fakeAPIError{code: "InvalidGroup.NotFound", message: "missing"}
	}
	f.sgID = ""
	if f.deletedOrder != nil {
		*f.deletedOrder = append(*f.deletedOrder, "ec2:sg:"+awsclient.ToString(in.GroupId))
	}
	return &ec2.DeleteSecurityGroupOutput{}, nil
}

func (f *fakeEC2) DescribeLaunchTemplates(_ context.Context, _ *ec2.DescribeLaunchTemplatesInput, _ ...func(*ec2.Options)) (*ec2.DescribeLaunchTemplatesOutput, error) {
	if f.ltID == "" {
		return nil, fakeAPIError{code: "InvalidLaunchTemplateName.NotFoundException", message: "missing"}
	}
	return &ec2.DescribeLaunchTemplatesOutput{
		LaunchTemplates: []ec2types.LaunchTemplate{{LaunchTemplateId: awsString(f.ltID)}},
	}, nil
}

func (f *fakeEC2) CreateLaunchTemplate(_ context.Context, in *ec2.CreateLaunchTemplateInput, _ ...func(*ec2.Options)) (*ec2.CreateLaunchTemplateOutput, error) {
	f.ltID = "lt-001"
	f.ltVersions = 1
	if in.LaunchTemplateData != nil {
		f.lastUserData = awsclient.ToString(in.LaunchTemplateData.UserData)
	}
	return &ec2.CreateLaunchTemplateOutput{
		LaunchTemplate: &ec2types.LaunchTemplate{LaunchTemplateId: awsString(f.ltID)},
	}, nil
}

func (f *fakeEC2) CreateLaunchTemplateVersion(_ context.Context, in *ec2.CreateLaunchTemplateVersionInput, _ ...func(*ec2.Options)) (*ec2.CreateLaunchTemplateVersionOutput, error) {
	f.ltVersions++
	if in.LaunchTemplateData != nil {
		f.lastUserData = awsclient.ToString(in.LaunchTemplateData.UserData)
	}
	return &ec2.CreateLaunchTemplateVersionOutput{}, nil
}

func (f *fakeEC2) ModifyLaunchTemplate(_ context.Context, _ *ec2.ModifyLaunchTemplateInput, _ ...func(*ec2.Options)) (*ec2.ModifyLaunchTemplateOutput, error) {
	return &ec2.ModifyLaunchTemplateOutput{}, nil
}

func (f *fakeEC2) DeleteLaunchTemplate(_ context.Context, in *ec2.DeleteLaunchTemplateInput, _ ...func(*ec2.Options)) (*ec2.DeleteLaunchTemplateOutput, error) {
	if f.ltID == "" {
		return nil, fakeAPIError{code: "InvalidLaunchTemplateId.NotFoundException", message: "missing"}
	}
	f.ltID = ""
	if f.deletedOrder != nil {
		*f.deletedOrder = append(*f.deletedOrder, "ec2:lt:"+awsclient.ToString(in.LaunchTemplateId))
	}
	return &ec2.DeleteLaunchTemplateOutput{}, nil
}

func (f *fakeEC2) DescribeInstances(_ context.Context, _ *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	if f.instanceID == "" {
		return &ec2.DescribeInstancesOutput{}, nil
	}
	return &ec2.DescribeInstancesOutput{
		Reservations: []ec2types.Reservation{{
			Instances: []ec2types.Instance{{
				InstanceId: awsString(f.instanceID),
				State:      &ec2types.InstanceState{Name: f.instanceState},
				BlockDeviceMappings: []ec2types.InstanceBlockDeviceMapping{{
					DeviceName: awsString("/dev/xvdf"),
					Ebs:        &ec2types.EbsInstanceBlockDevice{VolumeId: awsString(f.volumeID)},
				}},
			}},
		}},
	}, nil
}

func (f *fakeEC2) RunInstances(_ context.Context, _ *ec2.RunInstancesInput, _ ...func(*ec2.Options)) (*ec2.RunInstancesOutput, error) {
	f.runInstancesCall++
	f.instanceID = "i-aws001"
	f.instanceState = ec2types.InstanceStateNameRunning
	f.volumeID = "vol-aws001"
	f.volumeState = ec2types.VolumeStateInUse
	return &ec2.RunInstancesOutput{
		Instances: []ec2types.Instance{{
			InstanceId: awsString(f.instanceID),
		}},
	}, nil
}

func (f *fakeEC2) StartInstances(_ context.Context, _ *ec2.StartInstancesInput, _ ...func(*ec2.Options)) (*ec2.StartInstancesOutput, error) {
	f.instanceState = ec2types.InstanceStateNameRunning
	return &ec2.StartInstancesOutput{}, nil
}

func (f *fakeEC2) StopInstances(_ context.Context, _ *ec2.StopInstancesInput, _ ...func(*ec2.Options)) (*ec2.StopInstancesOutput, error) {
	f.instanceState = ec2types.InstanceStateNameStopped
	return &ec2.StopInstancesOutput{}, nil
}

func (f *fakeEC2) TerminateInstances(_ context.Context, in *ec2.TerminateInstancesInput, _ ...func(*ec2.Options)) (*ec2.TerminateInstancesOutput, error) {
	if f.instanceID == "" {
		return nil, fakeAPIError{code: "InvalidInstanceID.NotFound", message: "missing"}
	}
	f.instanceState = ec2types.InstanceStateNameTerminated
	f.volumeState = ec2types.VolumeStateAvailable
	if f.deletedOrder != nil {
		*f.deletedOrder = append(*f.deletedOrder, "ec2:terminate:"+in.InstanceIds[0])
	}
	return &ec2.TerminateInstancesOutput{}, nil
}

func (f *fakeEC2) DescribeVolumes(_ context.Context, _ *ec2.DescribeVolumesInput, _ ...func(*ec2.Options)) (*ec2.DescribeVolumesOutput, error) {
	if f.volumeID == "" {
		return nil, fakeAPIError{code: "InvalidVolume.NotFound", message: "missing"}
	}
	return &ec2.DescribeVolumesOutput{
		Volumes: []ec2types.Volume{{
			VolumeId: awsString(f.volumeID),
			State:    f.volumeState,
		}},
	}, nil
}

func (f *fakeEC2) DeleteVolume(_ context.Context, in *ec2.DeleteVolumeInput, _ ...func(*ec2.Options)) (*ec2.DeleteVolumeOutput, error) {
	if f.volumeID == "" {
		return nil, fakeAPIError{code: "InvalidVolume.NotFound", message: "missing"}
	}
	f.volumeID = ""
	if f.deletedOrder != nil {
		*f.deletedOrder = append(*f.deletedOrder, "ec2:volume:"+awsclient.ToString(in.VolumeId))
	}
	return &ec2.DeleteVolumeOutput{}, nil
}

func (f *fakeEC2) CreateTags(_ context.Context, _ *ec2.CreateTagsInput, _ ...func(*ec2.Options)) (*ec2.CreateTagsOutput, error) {
	return &ec2.CreateTagsOutput{}, nil
}

type fakeSSM struct {
	sentCommands   []string
	toolchainBuilt bool
	fingerprint    string
	authSignedIn   bool
}

func (f *fakeSSM) GetParameter(_ context.Context, _ *ssm.GetParameterInput, _ ...func(*ssm.Options)) (*ssm.GetParameterOutput, error) {
	return &ssm.GetParameterOutput{
		Parameter: &ssmtypes.Parameter{Value: awsString("ami-0abcdef1234567890")},
	}, nil
}

func (f *fakeSSM) DescribeInstanceInformation(_ context.Context, in *ssm.DescribeInstanceInformationInput, _ ...func(*ssm.Options)) (*ssm.DescribeInstanceInformationOutput, error) {
	id := in.Filters[0].Values[0]
	return &ssm.DescribeInstanceInformationOutput{
		InstanceInformationList: []ssmtypes.InstanceInformation{{
			InstanceId: awsString(id),
			PingStatus: ssmtypes.PingStatusOnline,
		}},
	}, nil
}

func (f *fakeSSM) SendCommand(_ context.Context, in *ssm.SendCommandInput, _ ...func(*ssm.Options)) (*ssm.SendCommandOutput, error) {
	cmd := in.Parameters["commands"][0]
	f.sentCommands = append(f.sentCommands, cmd)
	return &ssm.SendCommandOutput{
		Command: &ssmtypes.Command{CommandId: awsString(cmd)},
	}, nil
}

func (f *fakeSSM) GetCommandInvocation(_ context.Context, in *ssm.GetCommandInvocationInput, _ ...func(*ssm.Options)) (*ssm.GetCommandInvocationOutput, error) {
	cmd := awsclient.ToString(in.CommandId)
	switch {
	case strings.Contains(cmd, "docker inspect"):
		return &ssm.GetCommandInvocationOutput{
			Status:                ssmtypes.CommandInvocationStatusSuccess,
			StandardOutputContent: awsString("true\n"),
		}, nil
	case strings.Contains(cmd, "cat /data/home/.config/orca-host/toolchain-fingerprint"):
		return &ssm.GetCommandInvocationOutput{
			Status:                ssmtypes.CommandInvocationStatusSuccess,
			StandardOutputContent: awsString(f.fingerprint),
		}, nil
	case strings.Contains(cmd, "docker build -t orca-host:local"):
		f.toolchainBuilt = true
		return &ssm.GetCommandInvocationOutput{
			Status: ssmtypes.CommandInvocationStatusSuccess,
		}, nil
	case strings.Contains(cmd, "orca-ide auth status --json"):
		if f.authSignedIn {
			return &ssm.GetCommandInvocationOutput{
				Status:                ssmtypes.CommandInvocationStatusSuccess,
				StandardOutputContent: awsString(`{"signedIn":true}`),
			}, nil
		}
		return &ssm.GetCommandInvocationOutput{
			Status:       ssmtypes.CommandInvocationStatusFailed,
			ResponseCode: 1,
		}, nil
	case strings.Contains(cmd, "orca-ide pair --mobile --relay --json"):
		return &ssm.GetCommandInvocationOutput{
			Status:                ssmtypes.CommandInvocationStatusSuccess,
			StandardOutputContent: awsString(`{"pairingUrl":"orca://pair?code=aws-mobile-test"}`),
		}, nil
	default:
		return &ssm.GetCommandInvocationOutput{
			Status:                ssmtypes.CommandInvocationStatusSuccess,
			StandardOutputContent: awsString("ok\n"),
		}, nil
	}
}

type fakeLambda struct {
	exists       bool
	envVars      map[string]string
	lastCodeZip  []byte
	functionURL  string
	permissions  []*lambda.AddPermissionInput
	deletedOrder *[]string
}

func (f *fakeLambda) GetFunction(_ context.Context, _ *lambda.GetFunctionInput, _ ...func(*lambda.Options)) (*lambda.GetFunctionOutput, error) {
	if !f.exists {
		return nil, fakeAPIError{code: "ResourceNotFoundException", message: "missing"}
	}
	return &lambda.GetFunctionOutput{
		Configuration: &lambdatypes.FunctionConfiguration{
			State:            lambdatypes.StateActive,
			LastUpdateStatus: lambdatypes.LastUpdateStatusSuccessful,
			Environment:      &lambdatypes.EnvironmentResponse{Variables: cloneStringMap(f.envVars)},
		},
	}, nil
}

func (f *fakeLambda) GetFunctionConfiguration(_ context.Context, _ *lambda.GetFunctionConfigurationInput, _ ...func(*lambda.Options)) (*lambda.GetFunctionConfigurationOutput, error) {
	if !f.exists {
		return nil, fakeAPIError{code: "ResourceNotFoundException", message: "missing"}
	}
	return &lambda.GetFunctionConfigurationOutput{
		State:            lambdatypes.StateActive,
		LastUpdateStatus: lambdatypes.LastUpdateStatusSuccessful,
		Environment:      &lambdatypes.EnvironmentResponse{Variables: cloneStringMap(f.envVars)},
	}, nil
}

func (f *fakeLambda) CreateFunction(_ context.Context, in *lambda.CreateFunctionInput, _ ...func(*lambda.Options)) (*lambda.CreateFunctionOutput, error) {
	f.exists = true
	f.lastCodeZip = in.Code.ZipFile
	f.envVars = cloneStringMap(in.Environment.Variables)
	return &lambda.CreateFunctionOutput{}, nil
}

func (f *fakeLambda) UpdateFunctionCode(_ context.Context, in *lambda.UpdateFunctionCodeInput, _ ...func(*lambda.Options)) (*lambda.UpdateFunctionCodeOutput, error) {
	f.lastCodeZip = in.ZipFile
	return &lambda.UpdateFunctionCodeOutput{}, nil
}

func (f *fakeLambda) UpdateFunctionConfiguration(_ context.Context, in *lambda.UpdateFunctionConfigurationInput, _ ...func(*lambda.Options)) (*lambda.UpdateFunctionConfigurationOutput, error) {
	if in.Environment != nil {
		f.envVars = cloneStringMap(in.Environment.Variables)
	}
	return &lambda.UpdateFunctionConfigurationOutput{}, nil
}

func (f *fakeLambda) DeleteFunction(_ context.Context, in *lambda.DeleteFunctionInput, _ ...func(*lambda.Options)) (*lambda.DeleteFunctionOutput, error) {
	if !f.exists {
		return nil, fakeAPIError{code: "ResourceNotFoundException", message: "missing"}
	}
	f.exists = false
	if f.deletedOrder != nil {
		*f.deletedOrder = append(*f.deletedOrder, "lambda:fn:"+awsclient.ToString(in.FunctionName))
	}
	return &lambda.DeleteFunctionOutput{}, nil
}

func (f *fakeLambda) GetFunctionUrlConfig(_ context.Context, _ *lambda.GetFunctionUrlConfigInput, _ ...func(*lambda.Options)) (*lambda.GetFunctionUrlConfigOutput, error) {
	if f.functionURL == "" {
		return nil, fakeAPIError{code: "ResourceNotFoundException", message: "missing"}
	}
	return &lambda.GetFunctionUrlConfigOutput{FunctionUrl: awsString(f.functionURL)}, nil
}

func (f *fakeLambda) CreateFunctionUrlConfig(_ context.Context, _ *lambda.CreateFunctionUrlConfigInput, _ ...func(*lambda.Options)) (*lambda.CreateFunctionUrlConfigOutput, error) {
	f.functionURL = "https://abc123.lambda-url.ap-south-1.on.aws/"
	return &lambda.CreateFunctionUrlConfigOutput{FunctionUrl: awsString(f.functionURL)}, nil
}

func (f *fakeLambda) DeleteFunctionUrlConfig(_ context.Context, in *lambda.DeleteFunctionUrlConfigInput, _ ...func(*lambda.Options)) (*lambda.DeleteFunctionUrlConfigOutput, error) {
	if f.functionURL == "" {
		return nil, fakeAPIError{code: "ResourceNotFoundException", message: "missing"}
	}
	f.functionURL = ""
	if f.deletedOrder != nil {
		*f.deletedOrder = append(*f.deletedOrder, "lambda:url:"+awsclient.ToString(in.FunctionName))
	}
	return &lambda.DeleteFunctionUrlConfigOutput{}, nil
}

func (f *fakeLambda) AddPermission(_ context.Context, in *lambda.AddPermissionInput, _ ...func(*lambda.Options)) (*lambda.AddPermissionOutput, error) {
	f.permissions = append(f.permissions, in)
	return &lambda.AddPermissionOutput{}, nil
}

func TestValidateRegionAndInstanceType(t *testing.T) {
	t.Parallel()

	if got, err := ValidateRegion(""); err != nil || got != DefaultRegion {
		t.Fatalf("ValidateRegion empty = (%q, %v), want %q", got, err, DefaultRegion)
	}
	if got, err := ValidateRegion("US-EAST-1"); err != nil || got != "us-east-1" {
		t.Fatalf("ValidateRegion US-EAST-1 = (%q, %v), want us-east-1", got, err)
	}
	if _, err := ValidateRegion("sin"); err == nil {
		t.Fatal("expected error for non-AWS region 'sin'")
	}

	if got, err := ValidateInstanceType(""); err != nil || got != DefaultInstanceType {
		t.Fatalf("ValidateInstanceType empty = (%q, %v), want %q", got, err, DefaultInstanceType)
	}
	for _, arm := range []string{"t4g.medium", "c7g.large", "m6g.xlarge", "r7g.medium"} {
		if _, err := ValidateInstanceType(arm); err == nil || !strings.Contains(err.Error(), "ARM64") {
			t.Fatalf("expected ARM64 rejection for %q, got %v", arm, err)
		}
	}
}

func TestPackageBootstrapZipSetsExecutablePermissions(t *testing.T) {
	t.Parallel()

	zipBytes, err := packageBootstrapZip([]byte("#!/bin/sh\necho hi\n"))
	if err != nil {
		t.Fatalf("packageBootstrapZip failed: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	if len(zr.File) != 1 || zr.File[0].Name != "bootstrap" {
		t.Fatalf("expected single 'bootstrap' file, got %+v", zr.File)
	}
	if mode := zr.File[0].Mode().Perm(); mode != 0o755 {
		t.Fatalf("bootstrap mode = %o, want 0755", mode)
	}
}

func TestLoadOrBuildControllerZipFromRepoRoot(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	lambdaMain := filepath.Join(repo, "controller", "cmd", "lambda", "main.go")
	if err := os.MkdirAll(filepath.Dir(lambdaMain), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(lambdaMain, []byte("package main\nfunc main(){}\n"), 0o644); err != nil {
		t.Fatalf("write main.go: %v", err)
	}

	runner := &fakeBuildRunner{}
	zipBytes, err := loadOrBuildControllerZip(context.Background(), runner, "", repo)
	if err != nil {
		t.Fatalf("loadOrBuildControllerZip failed: %v", err)
	}
	if runner.lastSpec.Name != "go" || !strings.Contains(strings.Join(runner.lastSpec.Env, ","), "GOARCH=arm64") {
		t.Fatalf("unexpected build spec: %+v", runner.lastSpec)
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	if len(zr.File) != 1 || zr.File[0].Name != "bootstrap" || zr.File[0].Mode().Perm() != 0o755 {
		t.Fatalf("unexpected zip contents: %+v", zr.File)
	}
}

func TestRunProvisioningIdempotentRedeployRotateAndDestroy(t *testing.T) {
	t.Parallel()

	zipFile := filepath.Join(t.TempDir(), "controller.zip")
	zipBytes, err := packageBootstrapZip([]byte("binary-content"))
	if err != nil {
		t.Fatalf("packageBootstrapZip: %v", err)
	}
	if err := os.WriteFile(zipFile, zipBytes, 0o600); err != nil {
		t.Fatalf("write zipFile: %v", err)
	}

	var deletedOrder []string
	iamClient := newFakeIAM(&deletedOrder)
	ddbClient := &fakeDynamo{tables: map[string]bool{}, deletedOrder: &deletedOrder}
	ec2Client := &fakeEC2{deletedOrder: &deletedOrder}
	ssmClient := &fakeSSM{authSignedIn: true}
	lambdaClient := &fakeLambda{deletedOrder: &deletedOrder}

	clients := Clients{
		STS:      &fakeSTS{account: "123456789012"},
		IAM:      iamClient,
		DynamoDB: ddbClient,
		EC2:      ec2Client,
		SSM:      ssmClient,
		Lambda:   lambdaClient,
	}

	m, err := manifest.Parse([]byte(`
version: "1"
toolchain:
  languages:
    go: "1.27.1"
configuration:
  git:
    name: "Ada Lovelace"
    email: "ada@example.com"
`))
	if err != nil {
		t.Fatalf("parse manifest: %v", err)
	}

	var out bytes.Buffer
	res, err := Run(context.Background(), Dependencies{
		Clients:       clients,
		In:            strings.NewReader("ghp_testtoken\n"),
		Out:           &out,
		PollInterval:  time.Millisecond,
		PollTimeout:   2 * time.Second,
		RetryInterval: time.Millisecond,
	}, Options{
		InstallationName:  "orca-aws1",
		Region:            "ap-south-1",
		ControllerZipPath: zipFile,
		Manifest:          &m,
	})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}

	if res.ControllerURL != "https://abc123.lambda-url.ap-south-1.on.aws" {
		t.Fatalf("unexpected ControllerURL: %q", res.ControllerURL)
	}
	if res.HostID != "i-aws001" || res.HostVolumeID != "vol-aws001" {
		t.Fatalf("unexpected Host IDs: %+v", res)
	}
	if res.OrcaPairingURL != "orca://pair?code=aws-mobile-test" {
		t.Fatalf("unexpected OrcaPairingURL: %q", res.OrcaPairingURL)
	}
	if !ssmClient.toolchainBuilt {
		t.Fatal("expected toolchain image to be built on first deploy")
	}

	// Verify user-data preserves existing Host State without blind mkfs.
	rawUD, err := base64.StdEncoding.DecodeString(ec2Client.lastUserData)
	if err != nil {
		t.Fatalf("decode user-data: %v", err)
	}
	if !strings.Contains(string(rawUD), "if ! blkid") || !strings.Contains(string(rawUD), "orca-host.service") {
		t.Fatalf("unexpected user-data script:\n%s", string(rawUD))
	}

	// Verify Lambda env vars exclude reserved AWS_REGION and include ORCA_INSTALLATION_NAME.
	if _, hasReserved := lambdaClient.envVars["AWS_REGION"]; hasReserved {
		t.Fatal("Lambda env vars must not set reserved AWS_REGION")
	}
	if lambdaClient.envVars["ORCA_INSTALLATION_NAME"] != "orca-aws1" || lambdaClient.envVars["HOST_PROVIDER"] != "aws" {
		t.Fatalf("unexpected Lambda envVars: %+v", lambdaClient.envVars)
	}

	// Verify BOTH Function URL public permissions were attached.
	if len(lambdaClient.permissions) != 2 {
		t.Fatalf("expected 2 AddPermission calls, got %d", len(lambdaClient.permissions))
	}
	if awsclient.ToString(lambdaClient.permissions[0].Action) != "lambda:InvokeFunctionUrl" ||
		awsclient.ToString(lambdaClient.permissions[1].Action) != "lambda:InvokeFunction" ||
		!awsclient.ToBool(lambdaClient.permissions[1].InvokedViaFunctionUrl) {
		t.Fatalf("unexpected Function URL permissions: %+v", lambdaClient.permissions)
	}

	// Idempotent second Run: toolchain matches persisted fingerprint -> skips rebuild, updates Lambda.
	ssmClient.toolchainBuilt = false
	ssmClient.fingerprint = m.ToolchainFingerprint()
	lambdaClient.permissions = nil
	res2, err := Run(context.Background(), Dependencies{
		Clients:       clients,
		Out:           &out,
		PollInterval:  time.Millisecond,
		PollTimeout:   2 * time.Second,
		RetryInterval: time.Millisecond,
	}, Options{
		InstallationName:  "orca-aws1",
		Region:            "ap-south-1",
		ExistingHostID:    res.HostID,
		ControllerZipPath: zipFile,
		Manifest:          &m,
		SkipHostBootstrap: true,
	})
	if err != nil {
		t.Fatalf("second Run failed: %v", err)
	}
	if res2.HostID != res.HostID || ec2Client.runInstancesCall != 1 {
		t.Fatalf("expected existing EC2 instance reused, runInstancesCall=%d", ec2Client.runInstancesCall)
	}
	if ssmClient.toolchainBuilt {
		t.Fatal("expected toolchain rebuild to be skipped when fingerprint matches")
	}

	// RotateControllerPairing must preserve all existing env vars.
	prevHash := lambdaClient.envVars["CONTROLLER_PAIRING_SECRET_HASH"]
	var pairOut bytes.Buffer
	if err := RotateControllerPairing(context.Background(), lambdaClient, &pairOut, res.ControllerApp, res.ControllerURL); err != nil {
		t.Fatalf("RotateControllerPairing failed: %v", err)
	}
	if lambdaClient.envVars["ORCA_HOST_ID"] != "i-aws001" || lambdaClient.envVars["AWS_DYNAMODB_TABLE"] != "orca-aws1-controller-state" {
		t.Fatalf("RotateControllerPairing dropped env vars: %+v", lambdaClient.envVars)
	}
	if lambdaClient.envVars["CONTROLLER_PAIRING_SECRET_HASH"] == prevHash {
		t.Fatal("expected CONTROLLER_PAIRING_SECRET_HASH to rotate")
	}

	// Lifecycle helpers: HostStatus, StopHost, WakeHost, RunContainerCommand.
	if err := StopHost(context.Background(), ec2Client, res.HostID); err != nil {
		t.Fatalf("StopHost failed: %v", err)
	}
	if st, err := HostStatus(context.Background(), ec2Client, res.HostID); err != nil || st != "stopped" {
		t.Fatalf("HostStatus = (%q, %v), want stopped", st, err)
	}
	if err := WakeHost(context.Background(), ec2Client, res.HostID); err != nil {
		t.Fatalf("WakeHost failed: %v", err)
	}
	if st, err := HostStatus(context.Background(), ec2Client, res.HostID); err != nil || st != "started" {
		t.Fatalf("HostStatus = (%q, %v), want started", st, err)
	}
	stdout, _, code, err := RunContainerCommand(context.Background(), ssmClient, res.HostID, "echo hi", time.Millisecond, time.Second)
	if err != nil || code != 0 || strings.TrimSpace(stdout) != "ok" {
		t.Fatalf("RunContainerCommand = (%q, %d, %v)", stdout, code, err)
	}

	// Destroy deletes all resources cleanly and is idempotent on repeat.
	target := DestroyTarget{
		InstallationName: res.InstallationName,
		HostID:           res.HostID,
		HostVolumeID:     res.HostVolumeID,
		LambdaFunction:   res.ControllerApp,
		DynamoTable:      res.DynamoTable,
		LaunchTemplateID: res.LaunchTemplateID,
		SecurityGroupID:  res.SecurityGroupID,
		ControllerRole:   res.ControllerRole,
		HostRole:         res.HostRole,
		HostProfile:      res.HostProfile,
		PollInterval:     time.Millisecond,
		PollTimeout:      time.Second,
	}
	if err := Destroy(context.Background(), clients, target); err != nil {
		t.Fatalf("Destroy failed: %v", err)
	}
	if len(deletedOrder) < 8 {
		t.Fatalf("expected all resources deleted, got %v", deletedOrder)
	}
	// Second Destroy call must succeed idempotently despite NotFound errors.
	if err := Destroy(context.Background(), clients, target); err != nil {
		t.Fatalf("second Destroy should be idempotent, got %v", err)
	}
}
