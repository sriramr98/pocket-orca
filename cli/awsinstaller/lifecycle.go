package awsinstaller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	awsclient "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/hosted-orca/cli/pairing"
)

// DestroyTarget identifies the AWS resources owned by one Installation.
type DestroyTarget struct {
	InstallationName string
	HostID           string
	HostVolumeID     string
	LambdaFunction   string
	DynamoTable      string
	LaunchTemplateID string
	SecurityGroupID  string
	ControllerRole   string
	HostRole         string
	HostProfile      string
	PollInterval     time.Duration
	PollTimeout      time.Duration
}

// HostStatus returns the normalized EC2 state ("started", "stopped", "starting",
// "stopping", or "missing") for hostID.
func HostStatus(ctx context.Context, client EC2API, hostID string) (string, error) {
	trimmed := strings.TrimSpace(hostID)
	if trimmed == "" {
		return "missing", nil
	}
	if client == nil {
		return "", errors.New("EC2 client is required")
	}
	out, err := client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
		InstanceIds: []string{trimmed},
	})
	if err != nil {
		if isAPIErrorCode(err, "InvalidInstanceID.NotFound") {
			return "missing", nil
		}
		return "", WrapAccessDeniedError("read EC2 Orca Host status", fmt.Errorf("describe EC2 instance %s: %w", trimmed, err))
	}
	for _, res := range out.Reservations {
		for _, inst := range res.Instances {
			if inst.State == nil {
				continue
			}
			switch inst.State.Name {
			case ec2types.InstanceStateNameStopped:
				return "stopped", nil
			case ec2types.InstanceStateNamePending:
				return "starting", nil
			case ec2types.InstanceStateNameRunning:
				return "started", nil
			case ec2types.InstanceStateNameStopping:
				return "stopping", nil
			case ec2types.InstanceStateNameShuttingDown, ec2types.InstanceStateNameTerminated:
				return "missing", nil
			default:
				return strings.ToLower(string(inst.State.Name)), nil
			}
		}
	}
	return "missing", nil
}

// WakeHost starts the EC2 Orca Host instance identified by hostID.
func WakeHost(ctx context.Context, client EC2API, hostID string) error {
	trimmed := strings.TrimSpace(hostID)
	if trimmed == "" {
		return errors.New("EC2 instance ID is required")
	}
	if client == nil {
		return errors.New("EC2 client is required")
	}
	_, err := client.StartInstances(ctx, &ec2.StartInstancesInput{
		InstanceIds: []string{trimmed},
	})
	if err == nil {
		return nil
	}
	if isAPIErrorCode(err, "IncorrectInstanceState") {
		state, stateErr := HostStatus(ctx, client, trimmed)
		if stateErr == nil && (state == "started" || state == "starting") {
			return nil
		}
	}
	return WrapAccessDeniedError("wake EC2 Orca Host "+trimmed, fmt.Errorf("start EC2 Orca Host %s: %w", trimmed, err))
}

// StopHost stops the EC2 Orca Host instance identified by hostID.
func StopHost(ctx context.Context, client EC2API, hostID string) error {
	trimmed := strings.TrimSpace(hostID)
	if trimmed == "" {
		return errors.New("EC2 instance ID is required")
	}
	if client == nil {
		return errors.New("EC2 client is required")
	}
	_, err := client.StopInstances(ctx, &ec2.StopInstancesInput{
		InstanceIds: []string{trimmed},
	})
	if err == nil {
		return nil
	}
	if isAPIErrorCode(err, "IncorrectInstanceState") {
		state, stateErr := HostStatus(ctx, client, trimmed)
		if stateErr == nil && (state == "stopped" || state == "stopping") {
			return nil
		}
	}
	return WrapAccessDeniedError("stop EC2 Orca Host "+trimmed, fmt.Errorf("stop EC2 Orca Host %s: %w", trimmed, err))
}

// RotateControllerPairing generates a new one-time Controller Pairing code and
// updates CONTROLLER_PAIRING_SECRET_HASH while preserving all existing Lambda env vars.
func RotateControllerPairing(
	ctx context.Context,
	client LambdaAPI,
	out io.Writer,
	functionName string,
	controllerURL string,
) error {
	if client == nil {
		return errors.New("Lambda client is required")
	}
	fn := strings.TrimSpace(functionName)
	if fn == "" {
		return errors.New("Lambda function name is required")
	}
	if out == nil {
		out = io.Discard
	}

	secret, secretHash, err := pairing.NewSecret()
	if err != nil {
		return err
	}

	cfg, err := client.GetFunctionConfiguration(ctx, &lambda.GetFunctionConfigurationInput{
		FunctionName: awsString(fn),
	})
	if err != nil {
		return WrapAccessDeniedError("read Lambda configuration "+fn, fmt.Errorf("read Lambda configuration %s: %w", fn, err))
	}

	envVars := map[string]string{}
	if cfg.Environment != nil {
		for k, v := range cfg.Environment.Variables {
			envVars[k] = v
		}
	}
	envVars["CONTROLLER_PAIRING_SECRET_HASH"] = secretHash

	if _, err := client.UpdateFunctionConfiguration(ctx, &lambda.UpdateFunctionConfigurationInput{
		FunctionName: awsString(fn),
		Environment: &lambdatypes.Environment{
			Variables: envVars,
		},
	}); err != nil {
		return WrapAccessDeniedError("update Controller Pairing secret on Lambda "+fn, fmt.Errorf("update Controller Pairing secret on Lambda %s: %w", fn, err))
	}
	if err := waitForLambdaReady(ctx, client, fn, time.Second, 60*time.Second); err != nil {
		return err
	}

	if strings.TrimSpace(controllerURL) == "" {
		urlOut, err := client.GetFunctionUrlConfig(ctx, &lambda.GetFunctionUrlConfigInput{
			FunctionName: awsString(fn),
		})
		if err != nil {
			return WrapAccessDeniedError("read Lambda Function URL "+fn, fmt.Errorf("read Lambda Function URL %s: %w", fn, err))
		}
		controllerURL = strings.TrimRight(strings.TrimSpace(awsclient.ToString(urlOut.FunctionUrl)), "/")
	}

	payload, err := pairing.FormatPayload(controllerURL, secret)
	if err != nil {
		return err
	}
	return printControllerPairing(out, controllerURL, secret, payload)
}

// RunContainerCommand runs cmd inside the orca-host Docker container over AWS SSM.
func RunContainerCommand(
	ctx context.Context,
	client SSMAPI,
	hostID string,
	cmd string,
	pollInterval time.Duration,
	pollTimeout time.Duration,
) (string, string, int32, error) {
	wrapped := "docker exec orca-host sh -lc " + posixSingleQuote(cmd)
	return RunHostShellCommand(ctx, client, hostID, wrapped, pollInterval, pollTimeout)
}

// RunHostShellCommand executes a shell script on the EC2 host via AWS SSM SendCommand.
func RunHostShellCommand(
	ctx context.Context,
	client SSMAPI,
	hostID string,
	script string,
	pollInterval time.Duration,
	pollTimeout time.Duration,
) (string, string, int32, error) {
	trimmedHost := strings.TrimSpace(hostID)
	if trimmedHost == "" {
		return "", "", -1, errors.New("EC2 instance ID is required")
	}
	if client == nil {
		return "", "", -1, errors.New("SSM client is required")
	}
	if pollInterval <= 0 {
		pollInterval = 500 * time.Millisecond
	}
	if pollTimeout <= 0 {
		pollTimeout = 60 * time.Second
	}

	sendOut, err := client.SendCommand(ctx, &ssm.SendCommandInput{
		DocumentName: awsString("AWS-RunShellScript"),
		InstanceIds:  []string{trimmedHost},
		Parameters: map[string][]string{
			"commands": {script},
		},
	})
	if err != nil {
		return "", "", -1, WrapAccessDeniedError("run SSM command on EC2 Orca Host "+trimmedHost, fmt.Errorf("ssm send command: %w", err))
	}
	if sendOut == nil || sendOut.Command == nil || awsclient.ToString(sendOut.Command.CommandId) == "" {
		return "", "", -1, errors.New("ssm send command returned empty command ID")
	}
	commandID := awsclient.ToString(sendOut.Command.CommandId)

	deadline := time.Now().Add(pollTimeout)
	for {
		inv, err := client.GetCommandInvocation(ctx, &ssm.GetCommandInvocationInput{
			CommandId:  awsString(commandID),
			InstanceId: awsString(trimmedHost),
		})
		if err != nil {
			if !isAPIErrorCode(err, "InvocationDoesNotExist") {
				return "", "", -1, WrapAccessDeniedError("read SSM command result on EC2 Orca Host "+trimmedHost, fmt.Errorf("ssm get command invocation: %w", err))
			}
		} else {
			switch inv.Status {
			case ssmtypes.CommandInvocationStatusSuccess, ssmtypes.CommandInvocationStatusFailed:
				return awsclient.ToString(inv.StandardOutputContent),
					awsclient.ToString(inv.StandardErrorContent),
					inv.ResponseCode,
					nil
			case ssmtypes.CommandInvocationStatusCancelled,
				ssmtypes.CommandInvocationStatusTimedOut,
				ssmtypes.CommandInvocationStatusCancelling:
				return awsclient.ToString(inv.StandardOutputContent),
					awsclient.ToString(inv.StandardErrorContent),
					inv.ResponseCode,
					fmt.Errorf("ssm command %s ended with status %s", commandID, inv.Status)
			}
		}

		if time.Now().After(deadline) {
			return "", "", -1, fmt.Errorf("timed out waiting for ssm command %s", commandID)
		}
		if err := sleepWithContext(ctx, pollInterval); err != nil {
			return "", "", -1, err
		}
	}
}

// Destroy deletes all AWS resources belonging to an Installation idempotently.
func Destroy(ctx context.Context, clients Clients, target DestroyTarget) error {
	pollInterval := target.PollInterval
	if pollInterval <= 0 {
		pollInterval = 2 * time.Second
	}
	pollTimeout := target.PollTimeout
	if pollTimeout <= 0 {
		pollTimeout = 3 * time.Minute
	}

	fillDestroyDefaults(&target)

	if target.LambdaFunction != "" && clients.Lambda != nil {
		if _, err := clients.Lambda.DeleteFunctionUrlConfig(ctx, &lambda.DeleteFunctionUrlConfigInput{
			FunctionName: awsString(target.LambdaFunction),
		}); err != nil && !isAPIErrorCode(err, "ResourceNotFoundException") {
			return WrapAccessDeniedError("destroy AWS resources", fmt.Errorf("delete Lambda Function URL %s: %w", target.LambdaFunction, err))
		}
		if _, err := clients.Lambda.DeleteFunction(ctx, &lambda.DeleteFunctionInput{
			FunctionName: awsString(target.LambdaFunction),
		}); err != nil && !isAPIErrorCode(err, "ResourceNotFoundException") {
			return WrapAccessDeniedError("destroy AWS resources", fmt.Errorf("delete Lambda function %s: %w", target.LambdaFunction, err))
		}
	}

	if target.DynamoTable != "" && clients.DynamoDB != nil {
		if _, err := clients.DynamoDB.DeleteTable(ctx, &dynamodb.DeleteTableInput{
			TableName: awsString(target.DynamoTable),
		}); err != nil && !isAPIErrorCode(err, "ResourceNotFoundException") {
			return WrapAccessDeniedError("destroy AWS resources", fmt.Errorf("delete DynamoDB table %s: %w", target.DynamoTable, err))
		}
	}

	if clients.EC2 != nil {
		if target.HostID != "" {
			if _, err := clients.EC2.TerminateInstances(ctx, &ec2.TerminateInstancesInput{
				InstanceIds: []string{target.HostID},
			}); err != nil && !isAPIErrorCode(err, "InvalidInstanceID.NotFound") {
				return WrapAccessDeniedError("destroy AWS resources", fmt.Errorf("terminate EC2 instance %s: %w", target.HostID, err))
			}
		}

		if target.HostVolumeID != "" {
			gone, err := waitForEBSVolumeDetached(ctx, clients.EC2, target.HostVolumeID, pollInterval, pollTimeout)
			if err != nil {
				return WrapAccessDeniedError("destroy AWS resources", err)
			}
			if !gone {
				if _, err := clients.EC2.DeleteVolume(ctx, &ec2.DeleteVolumeInput{
					VolumeId: awsString(target.HostVolumeID),
				}); err != nil && !isAPIErrorCode(err, "InvalidVolume.NotFound") {
					return WrapAccessDeniedError("destroy AWS resources", fmt.Errorf("delete EBS volume %s: %w", target.HostVolumeID, err))
				}
			}
		}

		if target.LaunchTemplateID != "" {
			if _, err := clients.EC2.DeleteLaunchTemplate(ctx, &ec2.DeleteLaunchTemplateInput{
				LaunchTemplateId: awsString(target.LaunchTemplateID),
			}); err != nil && !isAPIErrorCode(err, "InvalidLaunchTemplateId.NotFoundException", "InvalidLaunchTemplateName.NotFoundException") {
				return WrapAccessDeniedError("destroy AWS resources", fmt.Errorf("delete launch template %s: %w", target.LaunchTemplateID, err))
			}
		}

		if target.SecurityGroupID != "" {
			if err := deleteSecurityGroupWithRetry(ctx, clients.EC2, target.SecurityGroupID, pollInterval, pollTimeout); err != nil {
				return WrapAccessDeniedError("destroy AWS resources", err)
			}
		}
	}

	if clients.IAM != nil {
		if target.ControllerRole != "" {
			if err := deleteIAMRole(ctx, clients.IAM, target.ControllerRole); err != nil {
				return WrapAccessDeniedError("destroy AWS resources", err)
			}
		}
		if target.HostProfile != "" {
			if err := deleteIAMInstanceProfile(ctx, clients.IAM, target.HostProfile); err != nil {
				return WrapAccessDeniedError("destroy AWS resources", err)
			}
		}
		if target.HostRole != "" {
			if err := deleteIAMRole(ctx, clients.IAM, target.HostRole); err != nil {
				return WrapAccessDeniedError("destroy AWS resources", err)
			}
		}
	}

	return nil
}

func fillDestroyDefaults(t *DestroyTarget) {
	name := strings.TrimSpace(t.InstallationName)
	if name == "" {
		return
	}
	if strings.TrimSpace(t.LambdaFunction) == "" {
		t.LambdaFunction = name + "-controller"
	}
	if strings.TrimSpace(t.DynamoTable) == "" {
		t.DynamoTable = name + "-controller-state"
	}
	if strings.TrimSpace(t.ControllerRole) == "" {
		t.ControllerRole = name + "-controller-role"
	}
	if strings.TrimSpace(t.HostRole) == "" {
		t.HostRole = name + "-host-role"
	}
	if strings.TrimSpace(t.HostProfile) == "" {
		t.HostProfile = name + "-host-profile"
	}
}

func waitForEBSVolumeDetached(
	ctx context.Context,
	client EC2API,
	volumeID string,
	pollInterval time.Duration,
	pollTimeout time.Duration,
) (bool, error) {
	deadline := time.Now().Add(pollTimeout)
	for {
		out, err := client.DescribeVolumes(ctx, &ec2.DescribeVolumesInput{
			VolumeIds: []string{volumeID},
		})
		if err != nil {
			if isAPIErrorCode(err, "InvalidVolume.NotFound") {
				return true, nil
			}
			if time.Now().After(deadline) {
				return false, fmt.Errorf("describe EBS volume %s: %w", volumeID, err)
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
			return false, fmt.Errorf("timed out waiting for EBS volume %s to detach", volumeID)
		}
		if err := sleepWithContext(ctx, pollInterval); err != nil {
			return false, err
		}
	}
}

func deleteSecurityGroupWithRetry(
	ctx context.Context,
	client EC2API,
	sgID string,
	pollInterval time.Duration,
	pollTimeout time.Duration,
) error {
	deadline := time.Now().Add(pollTimeout)
	for {
		_, err := client.DeleteSecurityGroup(ctx, &ec2.DeleteSecurityGroupInput{
			GroupId: awsString(sgID),
		})
		if err == nil || isAPIErrorCode(err, "InvalidGroup.NotFound") {
			return nil
		}
		if !isAPIErrorCode(err, "DependencyViolation") || time.Now().After(deadline) {
			return fmt.Errorf("delete security group %s: %w", sgID, err)
		}
		if err := sleepWithContext(ctx, pollInterval); err != nil {
			return err
		}
	}
}

func deleteIAMInstanceProfile(ctx context.Context, client IAMAPI, profileName string) error {
	out, err := client.GetInstanceProfile(ctx, &iam.GetInstanceProfileInput{
		InstanceProfileName: awsString(profileName),
	})
	if err != nil {
		if isAPIErrorCode(err, "NoSuchEntity", "NoSuchEntityException") {
			return nil
		}
		return fmt.Errorf("get IAM instance profile %s: %w", profileName, err)
	}
	if out.InstanceProfile != nil {
		for _, r := range out.InstanceProfile.Roles {
			if _, err := client.RemoveRoleFromInstanceProfile(ctx, &iam.RemoveRoleFromInstanceProfileInput{
				InstanceProfileName: awsString(profileName),
				RoleName:            r.RoleName,
			}); err != nil && !isAPIErrorCode(err, "NoSuchEntity", "NoSuchEntityException") {
				return fmt.Errorf("remove role from instance profile %s: %w", profileName, err)
			}
		}
	}
	if _, err := client.DeleteInstanceProfile(ctx, &iam.DeleteInstanceProfileInput{
		InstanceProfileName: awsString(profileName),
	}); err != nil && !isAPIErrorCode(err, "NoSuchEntity", "NoSuchEntityException") {
		return fmt.Errorf("delete IAM instance profile %s: %w", profileName, err)
	}
	return nil
}

func deleteIAMRole(ctx context.Context, client IAMAPI, roleName string) error {
	inlineOut, err := client.ListRolePolicies(ctx, &iam.ListRolePoliciesInput{
		RoleName: awsString(roleName),
	})
	if err != nil {
		if isAPIErrorCode(err, "NoSuchEntity", "NoSuchEntityException") {
			return nil
		}
		return fmt.Errorf("list inline policies on role %s: %w", roleName, err)
	}
	for _, polName := range inlineOut.PolicyNames {
		if _, err := client.DeleteRolePolicy(ctx, &iam.DeleteRolePolicyInput{
			RoleName:   awsString(roleName),
			PolicyName: awsString(polName),
		}); err != nil && !isAPIErrorCode(err, "NoSuchEntity", "NoSuchEntityException") {
			return fmt.Errorf("delete inline policy %s on role %s: %w", polName, roleName, err)
		}
	}

	attachedOut, err := client.ListAttachedRolePolicies(ctx, &iam.ListAttachedRolePoliciesInput{
		RoleName: awsString(roleName),
	})
	if err != nil && !isAPIErrorCode(err, "NoSuchEntity", "NoSuchEntityException") {
		return fmt.Errorf("list attached policies on role %s: %w", roleName, err)
	}
	if attachedOut != nil {
		for _, pol := range attachedOut.AttachedPolicies {
			if _, err := client.DetachRolePolicy(ctx, &iam.DetachRolePolicyInput{
				RoleName:  awsString(roleName),
				PolicyArn: pol.PolicyArn,
			}); err != nil && !isAPIErrorCode(err, "NoSuchEntity", "NoSuchEntityException") {
				return fmt.Errorf("detach policy %s from role %s: %w", awsclient.ToString(pol.PolicyArn), roleName, err)
			}
		}
	}

	if _, err := client.DeleteRole(ctx, &iam.DeleteRoleInput{
		RoleName: awsString(roleName),
	}); err != nil && !isAPIErrorCode(err, "NoSuchEntity", "NoSuchEntityException") {
		return fmt.Errorf("delete IAM role %s: %w", roleName, err)
	}
	return nil
}
