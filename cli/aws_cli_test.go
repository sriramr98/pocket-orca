package main

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	"github.com/hosted-orca/cli/awsinstaller"
	"github.com/hosted-orca/cli/installer"
	"github.com/hosted-orca/cli/userconfig"
)

type cliFakeAPIError struct {
	code string
}

func (e cliFakeAPIError) Error() string                 { return e.code }
func (e cliFakeAPIError) ErrorCode() string             { return e.code }
func (e cliFakeAPIError) ErrorMessage() string          { return e.code }
func (e cliFakeAPIError) ErrorFault() smithy.ErrorFault { return smithy.FaultClient }

type cliFakeSTS struct{}

func (cliFakeSTS) GetCallerIdentity(_ context.Context, _ *sts.GetCallerIdentityInput, _ ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error) {
	return &sts.GetCallerIdentityOutput{
		Account: awsclient.String("111122223333"),
		Arn:     awsclient.String("arn:aws:iam::111122223333:user/cli-test"),
		UserId:  awsclient.String("AIDACLITEST"),
	}, nil
}

type cliFakeIAM struct {
	roles    map[string]string
	profiles map[string][]string
}

func (f *cliFakeIAM) GetRole(_ context.Context, in *iam.GetRoleInput, _ ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
	n := awsclient.ToString(in.RoleName)
	arn, ok := f.roles[n]
	if !ok {
		return nil, cliFakeAPIError{code: "NoSuchEntity"}
	}
	return &iam.GetRoleOutput{Role: &iamtypes.Role{RoleName: awsclient.String(n), Arn: awsclient.String(arn)}}, nil
}
func (f *cliFakeIAM) CreateRole(_ context.Context, in *iam.CreateRoleInput, _ ...func(*iam.Options)) (*iam.CreateRoleOutput, error) {
	n := awsclient.ToString(in.RoleName)
	arn := "arn:aws:iam::111122223333:role/" + n
	f.roles[n] = arn
	return &iam.CreateRoleOutput{Role: &iamtypes.Role{RoleName: awsclient.String(n), Arn: awsclient.String(arn)}}, nil
}
func (f *cliFakeIAM) PutRolePolicy(_ context.Context, _ *iam.PutRolePolicyInput, _ ...func(*iam.Options)) (*iam.PutRolePolicyOutput, error) {
	return &iam.PutRolePolicyOutput{}, nil
}
func (f *cliFakeIAM) DeleteRolePolicy(_ context.Context, _ *iam.DeleteRolePolicyInput, _ ...func(*iam.Options)) (*iam.DeleteRolePolicyOutput, error) {
	return &iam.DeleteRolePolicyOutput{}, nil
}
func (f *cliFakeIAM) ListRolePolicies(_ context.Context, _ *iam.ListRolePoliciesInput, _ ...func(*iam.Options)) (*iam.ListRolePoliciesOutput, error) {
	return &iam.ListRolePoliciesOutput{}, nil
}
func (f *cliFakeIAM) AttachRolePolicy(_ context.Context, _ *iam.AttachRolePolicyInput, _ ...func(*iam.Options)) (*iam.AttachRolePolicyOutput, error) {
	return &iam.AttachRolePolicyOutput{}, nil
}
func (f *cliFakeIAM) DetachRolePolicy(_ context.Context, _ *iam.DetachRolePolicyInput, _ ...func(*iam.Options)) (*iam.DetachRolePolicyOutput, error) {
	return &iam.DetachRolePolicyOutput{}, nil
}
func (f *cliFakeIAM) ListAttachedRolePolicies(_ context.Context, _ *iam.ListAttachedRolePoliciesInput, _ ...func(*iam.Options)) (*iam.ListAttachedRolePoliciesOutput, error) {
	return &iam.ListAttachedRolePoliciesOutput{}, nil
}
func (f *cliFakeIAM) DeleteRole(_ context.Context, in *iam.DeleteRoleInput, _ ...func(*iam.Options)) (*iam.DeleteRoleOutput, error) {
	delete(f.roles, awsclient.ToString(in.RoleName))
	return &iam.DeleteRoleOutput{}, nil
}
func (f *cliFakeIAM) GetInstanceProfile(_ context.Context, in *iam.GetInstanceProfileInput, _ ...func(*iam.Options)) (*iam.GetInstanceProfileOutput, error) {
	n := awsclient.ToString(in.InstanceProfileName)
	roles, ok := f.profiles[n]
	if !ok {
		return nil, cliFakeAPIError{code: "NoSuchEntity"}
	}
	var outRoles []iamtypes.Role
	for _, r := range roles {
		outRoles = append(outRoles, iamtypes.Role{RoleName: awsclient.String(r)})
	}
	return &iam.GetInstanceProfileOutput{InstanceProfile: &iamtypes.InstanceProfile{InstanceProfileName: awsclient.String(n), Roles: outRoles}}, nil
}
func (f *cliFakeIAM) CreateInstanceProfile(_ context.Context, in *iam.CreateInstanceProfileInput, _ ...func(*iam.Options)) (*iam.CreateInstanceProfileOutput, error) {
	f.profiles[awsclient.ToString(in.InstanceProfileName)] = nil
	return &iam.CreateInstanceProfileOutput{}, nil
}
func (f *cliFakeIAM) AddRoleToInstanceProfile(_ context.Context, in *iam.AddRoleToInstanceProfileInput, _ ...func(*iam.Options)) (*iam.AddRoleToInstanceProfileOutput, error) {
	p := awsclient.ToString(in.InstanceProfileName)
	f.profiles[p] = append(f.profiles[p], awsclient.ToString(in.RoleName))
	return &iam.AddRoleToInstanceProfileOutput{}, nil
}
func (f *cliFakeIAM) RemoveRoleFromInstanceProfile(_ context.Context, in *iam.RemoveRoleFromInstanceProfileInput, _ ...func(*iam.Options)) (*iam.RemoveRoleFromInstanceProfileOutput, error) {
	f.profiles[awsclient.ToString(in.InstanceProfileName)] = nil
	return &iam.RemoveRoleFromInstanceProfileOutput{}, nil
}
func (f *cliFakeIAM) DeleteInstanceProfile(_ context.Context, in *iam.DeleteInstanceProfileInput, _ ...func(*iam.Options)) (*iam.DeleteInstanceProfileOutput, error) {
	delete(f.profiles, awsclient.ToString(in.InstanceProfileName))
	return &iam.DeleteInstanceProfileOutput{}, nil
}
func (f *cliFakeIAM) SimulatePrincipalPolicy(_ context.Context, in *iam.SimulatePrincipalPolicyInput, _ ...func(*iam.Options)) (*iam.SimulatePrincipalPolicyOutput, error) {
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
func (f *cliFakeIAM) GetUser(_ context.Context, in *iam.GetUserInput, _ ...func(*iam.Options)) (*iam.GetUserOutput, error) {
	return nil, cliFakeAPIError{code: "NoSuchEntity"}
}
func (f *cliFakeIAM) CreateUser(_ context.Context, in *iam.CreateUserInput, _ ...func(*iam.Options)) (*iam.CreateUserOutput, error) {
	n := awsclient.ToString(in.UserName)
	return &iam.CreateUserOutput{User: &iamtypes.User{UserName: awsclient.String(n), Arn: awsclient.String("arn:aws:iam::111122223333:user/" + n)}}, nil
}
func (f *cliFakeIAM) GetPolicy(_ context.Context, _ *iam.GetPolicyInput, _ ...func(*iam.Options)) (*iam.GetPolicyOutput, error) {
	return nil, cliFakeAPIError{code: "NoSuchEntity"}
}
func (f *cliFakeIAM) CreatePolicy(_ context.Context, in *iam.CreatePolicyInput, _ ...func(*iam.Options)) (*iam.CreatePolicyOutput, error) {
	n := awsclient.ToString(in.PolicyName)
	return &iam.CreatePolicyOutput{Policy: &iamtypes.Policy{PolicyName: awsclient.String(n), Arn: awsclient.String("arn:aws:iam::111122223333:policy/" + n)}}, nil
}
func (f *cliFakeIAM) ListPolicyVersions(_ context.Context, _ *iam.ListPolicyVersionsInput, _ ...func(*iam.Options)) (*iam.ListPolicyVersionsOutput, error) {
	return &iam.ListPolicyVersionsOutput{}, nil
}
func (f *cliFakeIAM) CreatePolicyVersion(_ context.Context, _ *iam.CreatePolicyVersionInput, _ ...func(*iam.Options)) (*iam.CreatePolicyVersionOutput, error) {
	return &iam.CreatePolicyVersionOutput{}, nil
}
func (f *cliFakeIAM) DeletePolicyVersion(_ context.Context, _ *iam.DeletePolicyVersionInput, _ ...func(*iam.Options)) (*iam.DeletePolicyVersionOutput, error) {
	return &iam.DeletePolicyVersionOutput{}, nil
}
func (f *cliFakeIAM) AttachUserPolicy(_ context.Context, _ *iam.AttachUserPolicyInput, _ ...func(*iam.Options)) (*iam.AttachUserPolicyOutput, error) {
	return &iam.AttachUserPolicyOutput{}, nil
}
func (f *cliFakeIAM) ListAccessKeys(_ context.Context, _ *iam.ListAccessKeysInput, _ ...func(*iam.Options)) (*iam.ListAccessKeysOutput, error) {
	return &iam.ListAccessKeysOutput{}, nil
}
func (f *cliFakeIAM) CreateAccessKey(_ context.Context, in *iam.CreateAccessKeyInput, _ ...func(*iam.Options)) (*iam.CreateAccessKeyOutput, error) {
	n := awsclient.ToString(in.UserName)
	return &iam.CreateAccessKeyOutput{
		AccessKey: &iamtypes.AccessKey{
			UserName:        awsclient.String(n),
			AccessKeyId:     awsclient.String("AKIACLITEST123456789"),
			SecretAccessKey: awsclient.String("cli-secret-test-value"),
		},
	}, nil
}

type cliFakeDynamo struct {
	tables map[string]bool
}

func (f *cliFakeDynamo) DescribeTable(_ context.Context, in *dynamodb.DescribeTableInput, _ ...func(*dynamodb.Options)) (*dynamodb.DescribeTableOutput, error) {
	if !f.tables[awsclient.ToString(in.TableName)] {
		return nil, cliFakeAPIError{code: "ResourceNotFoundException"}
	}
	return &dynamodb.DescribeTableOutput{Table: &ddbtypes.TableDescription{TableStatus: ddbtypes.TableStatusActive}}, nil
}
func (f *cliFakeDynamo) CreateTable(_ context.Context, in *dynamodb.CreateTableInput, _ ...func(*dynamodb.Options)) (*dynamodb.CreateTableOutput, error) {
	f.tables[awsclient.ToString(in.TableName)] = true
	return &dynamodb.CreateTableOutput{}, nil
}
func (f *cliFakeDynamo) DeleteTable(_ context.Context, in *dynamodb.DeleteTableInput, _ ...func(*dynamodb.Options)) (*dynamodb.DeleteTableOutput, error) {
	delete(f.tables, awsclient.ToString(in.TableName))
	return &dynamodb.DeleteTableOutput{}, nil
}

type cliFakeEC2 struct {
	state       ec2types.InstanceStateName
	hostID      string
	volumeID    string
	volumeState ec2types.VolumeState
	sgID        string
	ltID        string
}

func (f *cliFakeEC2) DescribeVpcs(_ context.Context, _ *ec2.DescribeVpcsInput, _ ...func(*ec2.Options)) (*ec2.DescribeVpcsOutput, error) {
	return &ec2.DescribeVpcsOutput{Vpcs: []ec2types.Vpc{{VpcId: awsclient.String("vpc-1")}}}, nil
}
func (f *cliFakeEC2) DescribeSecurityGroups(_ context.Context, _ *ec2.DescribeSecurityGroupsInput, _ ...func(*ec2.Options)) (*ec2.DescribeSecurityGroupsOutput, error) {
	if f.sgID == "" {
		return &ec2.DescribeSecurityGroupsOutput{}, nil
	}
	return &ec2.DescribeSecurityGroupsOutput{SecurityGroups: []ec2types.SecurityGroup{{GroupId: awsclient.String(f.sgID)}}}, nil
}
func (f *cliFakeEC2) CreateSecurityGroup(_ context.Context, _ *ec2.CreateSecurityGroupInput, _ ...func(*ec2.Options)) (*ec2.CreateSecurityGroupOutput, error) {
	f.sgID = "sg-cli1"
	return &ec2.CreateSecurityGroupOutput{GroupId: awsclient.String(f.sgID)}, nil
}
func (f *cliFakeEC2) DeleteSecurityGroup(_ context.Context, _ *ec2.DeleteSecurityGroupInput, _ ...func(*ec2.Options)) (*ec2.DeleteSecurityGroupOutput, error) {
	f.sgID = ""
	return &ec2.DeleteSecurityGroupOutput{}, nil
}
func (f *cliFakeEC2) DescribeLaunchTemplates(_ context.Context, _ *ec2.DescribeLaunchTemplatesInput, _ ...func(*ec2.Options)) (*ec2.DescribeLaunchTemplatesOutput, error) {
	if f.ltID == "" {
		return nil, cliFakeAPIError{code: "InvalidLaunchTemplateName.NotFoundException"}
	}
	return &ec2.DescribeLaunchTemplatesOutput{LaunchTemplates: []ec2types.LaunchTemplate{{LaunchTemplateId: awsclient.String(f.ltID)}}}, nil
}
func (f *cliFakeEC2) CreateLaunchTemplate(_ context.Context, _ *ec2.CreateLaunchTemplateInput, _ ...func(*ec2.Options)) (*ec2.CreateLaunchTemplateOutput, error) {
	f.ltID = "lt-cli1"
	return &ec2.CreateLaunchTemplateOutput{LaunchTemplate: &ec2types.LaunchTemplate{LaunchTemplateId: awsclient.String(f.ltID)}}, nil
}
func (f *cliFakeEC2) CreateLaunchTemplateVersion(_ context.Context, _ *ec2.CreateLaunchTemplateVersionInput, _ ...func(*ec2.Options)) (*ec2.CreateLaunchTemplateVersionOutput, error) {
	return &ec2.CreateLaunchTemplateVersionOutput{}, nil
}
func (f *cliFakeEC2) ModifyLaunchTemplate(_ context.Context, _ *ec2.ModifyLaunchTemplateInput, _ ...func(*ec2.Options)) (*ec2.ModifyLaunchTemplateOutput, error) {
	return &ec2.ModifyLaunchTemplateOutput{}, nil
}
func (f *cliFakeEC2) DeleteLaunchTemplate(_ context.Context, _ *ec2.DeleteLaunchTemplateInput, _ ...func(*ec2.Options)) (*ec2.DeleteLaunchTemplateOutput, error) {
	f.ltID = ""
	return &ec2.DeleteLaunchTemplateOutput{}, nil
}
func (f *cliFakeEC2) DescribeInstances(_ context.Context, _ *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	if f.hostID == "" {
		return &ec2.DescribeInstancesOutput{}, nil
	}
	return &ec2.DescribeInstancesOutput{
		Reservations: []ec2types.Reservation{{
			Instances: []ec2types.Instance{{
				InstanceId: awsclient.String(f.hostID),
				State:      &ec2types.InstanceState{Name: f.state},
				BlockDeviceMappings: []ec2types.InstanceBlockDeviceMapping{{
					DeviceName: awsclient.String("/dev/xvdf"),
					Ebs:        &ec2types.EbsInstanceBlockDevice{VolumeId: awsclient.String(f.volumeID)},
				}},
			}},
		}},
	}, nil
}
func (f *cliFakeEC2) RunInstances(_ context.Context, _ *ec2.RunInstancesInput, _ ...func(*ec2.Options)) (*ec2.RunInstancesOutput, error) {
	f.hostID = "i-cli1"
	f.volumeID = "vol-cli1"
	f.state = ec2types.InstanceStateNameRunning
	f.volumeState = ec2types.VolumeStateInUse
	return &ec2.RunInstancesOutput{Instances: []ec2types.Instance{{InstanceId: awsclient.String(f.hostID)}}}, nil
}
func (f *cliFakeEC2) StartInstances(_ context.Context, _ *ec2.StartInstancesInput, _ ...func(*ec2.Options)) (*ec2.StartInstancesOutput, error) {
	f.state = ec2types.InstanceStateNameRunning
	return &ec2.StartInstancesOutput{}, nil
}
func (f *cliFakeEC2) StopInstances(_ context.Context, _ *ec2.StopInstancesInput, _ ...func(*ec2.Options)) (*ec2.StopInstancesOutput, error) {
	f.state = ec2types.InstanceStateNameStopped
	return &ec2.StopInstancesOutput{}, nil
}
func (f *cliFakeEC2) TerminateInstances(_ context.Context, _ *ec2.TerminateInstancesInput, _ ...func(*ec2.Options)) (*ec2.TerminateInstancesOutput, error) {
	f.state = ec2types.InstanceStateNameTerminated
	f.volumeState = ec2types.VolumeStateAvailable
	return &ec2.TerminateInstancesOutput{}, nil
}
func (f *cliFakeEC2) DescribeVolumes(_ context.Context, _ *ec2.DescribeVolumesInput, _ ...func(*ec2.Options)) (*ec2.DescribeVolumesOutput, error) {
	if f.volumeID == "" {
		return nil, cliFakeAPIError{code: "InvalidVolume.NotFound"}
	}
	return &ec2.DescribeVolumesOutput{Volumes: []ec2types.Volume{{VolumeId: awsclient.String(f.volumeID), State: f.volumeState}}}, nil
}
func (f *cliFakeEC2) DeleteVolume(_ context.Context, _ *ec2.DeleteVolumeInput, _ ...func(*ec2.Options)) (*ec2.DeleteVolumeOutput, error) {
	f.volumeID = ""
	return &ec2.DeleteVolumeOutput{}, nil
}
func (f *cliFakeEC2) CreateTags(_ context.Context, _ *ec2.CreateTagsInput, _ ...func(*ec2.Options)) (*ec2.CreateTagsOutput, error) {
	return &ec2.CreateTagsOutput{}, nil
}

type cliFakeSSM struct {
	commands []string
}

func (f *cliFakeSSM) GetParameter(_ context.Context, _ *ssm.GetParameterInput, _ ...func(*ssm.Options)) (*ssm.GetParameterOutput, error) {
	return &ssm.GetParameterOutput{Parameter: &ssmtypes.Parameter{Value: awsclient.String("ami-1")}}, nil
}
func (f *cliFakeSSM) DescribeInstanceInformation(_ context.Context, in *ssm.DescribeInstanceInformationInput, _ ...func(*ssm.Options)) (*ssm.DescribeInstanceInformationOutput, error) {
	return &ssm.DescribeInstanceInformationOutput{
		InstanceInformationList: []ssmtypes.InstanceInformation{{
			InstanceId: awsclient.String(in.Filters[0].Values[0]),
			PingStatus: ssmtypes.PingStatusOnline,
		}},
	}, nil
}
func (f *cliFakeSSM) SendCommand(_ context.Context, in *ssm.SendCommandInput, _ ...func(*ssm.Options)) (*ssm.SendCommandOutput, error) {
	cmd := in.Parameters["commands"][0]
	f.commands = append(f.commands, cmd)
	return &ssm.SendCommandOutput{Command: &ssmtypes.Command{CommandId: awsclient.String(cmd)}}, nil
}
func (f *cliFakeSSM) GetCommandInvocation(_ context.Context, in *ssm.GetCommandInvocationInput, _ ...func(*ssm.Options)) (*ssm.GetCommandInvocationOutput, error) {
	cmd := awsclient.ToString(in.CommandId)
	if strings.Contains(cmd, "docker inspect") {
		return &ssm.GetCommandInvocationOutput{Status: ssmtypes.CommandInvocationStatusSuccess, StandardOutputContent: awsclient.String("true\n")}, nil
	}
	return &ssm.GetCommandInvocationOutput{Status: ssmtypes.CommandInvocationStatusSuccess, StandardOutputContent: awsclient.String("remote-ok\n")}, nil
}

type cliFakeLambda struct {
	exists      bool
	envVars     map[string]string
	functionURL string
}

func (f *cliFakeLambda) GetFunction(_ context.Context, _ *lambda.GetFunctionInput, _ ...func(*lambda.Options)) (*lambda.GetFunctionOutput, error) {
	if !f.exists {
		return nil, cliFakeAPIError{code: "ResourceNotFoundException"}
	}
	return &lambda.GetFunctionOutput{
		Configuration: &lambdatypes.FunctionConfiguration{
			State:            lambdatypes.StateActive,
			LastUpdateStatus: lambdatypes.LastUpdateStatusSuccessful,
			Environment:      &lambdatypes.EnvironmentResponse{Variables: f.envVars},
		},
	}, nil
}
func (f *cliFakeLambda) GetFunctionConfiguration(_ context.Context, _ *lambda.GetFunctionConfigurationInput, _ ...func(*lambda.Options)) (*lambda.GetFunctionConfigurationOutput, error) {
	if !f.exists {
		return nil, cliFakeAPIError{code: "ResourceNotFoundException"}
	}
	return &lambda.GetFunctionConfigurationOutput{
		State:            lambdatypes.StateActive,
		LastUpdateStatus: lambdatypes.LastUpdateStatusSuccessful,
		Environment:      &lambdatypes.EnvironmentResponse{Variables: f.envVars},
	}, nil
}
func (f *cliFakeLambda) CreateFunction(_ context.Context, in *lambda.CreateFunctionInput, _ ...func(*lambda.Options)) (*lambda.CreateFunctionOutput, error) {
	f.exists = true
	f.envVars = in.Environment.Variables
	return &lambda.CreateFunctionOutput{}, nil
}
func (f *cliFakeLambda) UpdateFunctionCode(_ context.Context, _ *lambda.UpdateFunctionCodeInput, _ ...func(*lambda.Options)) (*lambda.UpdateFunctionCodeOutput, error) {
	return &lambda.UpdateFunctionCodeOutput{}, nil
}
func (f *cliFakeLambda) UpdateFunctionConfiguration(_ context.Context, in *lambda.UpdateFunctionConfigurationInput, _ ...func(*lambda.Options)) (*lambda.UpdateFunctionConfigurationOutput, error) {
	if in.Environment != nil {
		f.envVars = in.Environment.Variables
	}
	return &lambda.UpdateFunctionConfigurationOutput{}, nil
}
func (f *cliFakeLambda) DeleteFunction(_ context.Context, _ *lambda.DeleteFunctionInput, _ ...func(*lambda.Options)) (*lambda.DeleteFunctionOutput, error) {
	f.exists = false
	return &lambda.DeleteFunctionOutput{}, nil
}
func (f *cliFakeLambda) GetFunctionUrlConfig(_ context.Context, _ *lambda.GetFunctionUrlConfigInput, _ ...func(*lambda.Options)) (*lambda.GetFunctionUrlConfigOutput, error) {
	if f.functionURL == "" {
		return nil, cliFakeAPIError{code: "ResourceNotFoundException"}
	}
	return &lambda.GetFunctionUrlConfigOutput{FunctionUrl: awsclient.String(f.functionURL)}, nil
}
func (f *cliFakeLambda) CreateFunctionUrlConfig(_ context.Context, _ *lambda.CreateFunctionUrlConfigInput, _ ...func(*lambda.Options)) (*lambda.CreateFunctionUrlConfigOutput, error) {
	f.functionURL = "https://cli.lambda-url.ap-south-1.on.aws/"
	return &lambda.CreateFunctionUrlConfigOutput{FunctionUrl: awsclient.String(f.functionURL)}, nil
}
func (f *cliFakeLambda) DeleteFunctionUrlConfig(_ context.Context, _ *lambda.DeleteFunctionUrlConfigInput, _ ...func(*lambda.Options)) (*lambda.DeleteFunctionUrlConfigOutput, error) {
	f.functionURL = ""
	return &lambda.DeleteFunctionUrlConfigOutput{}, nil
}
func (f *cliFakeLambda) AddPermission(_ context.Context, _ *lambda.AddPermissionInput, _ ...func(*lambda.Options)) (*lambda.AddPermissionOutput, error) {
	return &lambda.AddPermissionOutput{}, nil
}

func makeTestZipFile(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	hdr := &zip.FileHeader{Name: "bootstrap", Method: zip.Deflate}
	hdr.SetMode(0o755)
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		t.Fatalf("CreateHeader: %v", err)
	}
	if _, err := w.Write([]byte("bootstrap-bin")); err != nil {
		t.Fatalf("Write zip: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("Close zip: %v", err)
	}
	p := filepath.Join(t.TempDir(), "controller.zip")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("WriteFile zip: %v", err)
	}
	return p
}

func TestAWSDeployLifecycleSSHListAndDestroy(t *testing.T) {
	t.Parallel()

	zipPath := makeTestZipFile(t)
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	iamMock := &cliFakeIAM{roles: map[string]string{}, profiles: map[string][]string{}}
	ddbMock := &cliFakeDynamo{tables: map[string]bool{}}
	ec2Mock := &cliFakeEC2{}
	ssmMock := &cliFakeSSM{}
	lambdaMock := &cliFakeLambda{}

	clients := awsinstaller.Clients{
		STS:      cliFakeSTS{},
		IAM:      iamMock,
		DynamoDB: ddbMock,
		EC2:      ec2Mock,
		SSM:      ssmMock,
		Lambda:   lambdaMock,
	}

	home := t.TempDir()
	runner := &fakeRunner{}
	var seenProfiles []string
	var out bytes.Buffer
	deps := cliDeps{
		getenv: func(k string) string { return "" },
		stdin:  strings.NewReader(""),
		stdout: &out,
		stderr: &out,
		runner: runner,
		newAWSClients: func(_ context.Context, _ string, profile string) (awsinstaller.Clients, error) {
			seenProfiles = append(seenProfiles, profile)
			return clients, nil
		},
		configPath: cfgPath,
		homeDir:    home,
		workDir:    t.TempDir(),
	}

	// 1. Deploy AWS installation with explicit --aws-profile.
	if err := runCLI(context.Background(), []string{
		"deploy",
		"--provider", "aws",
		"--aws-profile", "hosted-orca",
		"--name", "myaws",
		"--region", "ap-south-1",
		"--controller-zip", zipPath,
		"--skip-host-bootstrap",
	}, deps); err != nil {
		t.Fatalf("aws deploy failed: %v", err)
	}

	cfg, err := userconfig.Load(cfgPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	inst, err := cfg.Resolve("myaws")
	if err != nil {
		t.Fatalf("resolve myaws: %v", err)
	}
	if inst.EffectiveProvider() != "aws" || inst.AWSProfile != "hosted-orca" || inst.HostID != "i-cli1" || inst.HostVolumeID != "vol-cli1" || inst.Region != "ap-south-1" {
		t.Fatalf("unexpected saved AWS installation: %+v", inst)
	}
	if len(seenProfiles) == 0 || seenProfiles[0] != "hosted-orca" {
		t.Fatalf("expected profile hosted-orca passed to AWS client builder, got %v", seenProfiles)
	}

	// Reject provider switch on existing installation.
	if err := runCLI(context.Background(), []string{"deploy", "--provider", "fly", "--name", "myaws"}, deps); err == nil {
		t.Fatal("expected error switching provider on existing installation")
	}

	// 2. List shows [aws].
	out.Reset()
	if err := runCLI(context.Background(), []string{"list"}, deps); err != nil {
		t.Fatalf("list failed: %v", err)
	}
	if !strings.Contains(out.String(), "* myaws  [aws]") {
		t.Fatalf("expected [aws] marker in list output:\n%s", out.String())
	}

	// 3. Stop, Status, Wake, Pair.
	if err := runCLI(context.Background(), []string{"stop"}, deps); err != nil {
		t.Fatalf("stop failed: %v", err)
	}
	out.Reset()
	if err := runCLI(context.Background(), []string{"status"}, deps); err != nil {
		t.Fatalf("status failed: %v", err)
	}
	if !strings.Contains(out.String(), "state stopped") || !strings.Contains(out.String(), "i-cli1") {
		t.Fatalf("unexpected status output:\n%s", out.String())
	}
	if err := runCLI(context.Background(), []string{"wake"}, deps); err != nil {
		t.Fatalf("wake failed: %v", err)
	}
	out.Reset()
	if err := runCLI(context.Background(), []string{"pair"}, deps); err != nil {
		t.Fatalf("pair failed: %v", err)
	}
	if !strings.Contains(out.String(), "orca-lifecycle://pair?") {
		t.Fatalf("expected deep link from pair:\n%s", out.String())
	}

	// 4. Non-interactive SSH uses SSM SendCommand (RunContainerCommand).
	out.Reset()
	if err := runCLI(context.Background(), []string{"ssh", "ls", "-la"}, deps); err != nil {
		t.Fatalf("ssh command failed: %v", err)
	}
	if !strings.Contains(out.String(), "remote-ok") {
		t.Fatalf("expected SSM output in ssh command, got:\n%s", out.String())
	}
	if len(ssmMock.commands) == 0 || !strings.Contains(ssmMock.commands[len(ssmMock.commands)-1], "ls -la") {
		t.Fatalf("expected ls -la executed via SSM, got %v", ssmMock.commands)
	}

	// 5. Interactive SSH invokes `aws ssm start-session`.
	runner.calls = nil
	if err := runCLI(context.Background(), []string{"ssh"}, deps); err != nil {
		t.Fatalf("interactive ssh failed: %v", err)
	}
	if len(runner.calls) != 1 || runner.calls[0].Name != "aws" ||
		!strings.Contains(strings.Join(runner.calls[0].Args, " "), "ssm start-session --target i-cli1 --region ap-south-1") ||
		!strings.Contains(strings.Join(runner.calls[0].Args, " "), "--profile hosted-orca") {
		t.Fatalf("unexpected interactive ssh invocation: %+v", runner.calls)
	}

	// 6. Destroy cleans up AWS installation from config.
	if err := runCLI(context.Background(), []string{"destroy", "--yes"}, deps); err != nil {
		t.Fatalf("destroy failed: %v", err)
	}
	reloaded, err := userconfig.Load(cfgPath)
	if err != nil {
		t.Fatalf("reload config: %v", err)
	}
	if len(reloaded.Installations) != 0 {
		t.Fatalf("expected all installations removed, got %+v", reloaded.Installations)
	}
}

func TestDeployRejectsARM64InstanceTypeOnAWS(t *testing.T) {
	t.Parallel()

	deps := cliDeps{
		getenv:     func(string) string { return "" },
		stdin:      strings.NewReader(""),
		stdout:     &bytes.Buffer{},
		stderr:     &bytes.Buffer{},
		configPath: filepath.Join(t.TempDir(), "config.json"),
		homeDir:    t.TempDir(),
		workDir:    t.TempDir(),
	}
	err := runCLI(context.Background(), []string{
		"deploy",
		"--provider", "aws",
		"--instance-type", "t4g.medium",
	}, deps)
	if err == nil || !strings.Contains(err.Error(), "ARM64") {
		t.Fatalf("expected ARM64 instance rejection, got %v", err)
	}
}

var _ = installer.ExecRunner{}
