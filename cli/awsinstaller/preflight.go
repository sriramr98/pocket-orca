package awsinstaller

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	awsclient "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

var (
	// ErrNoCredentials indicates no usable AWS credentials were found in profile, environment, or metadata.
	ErrNoCredentials = errors.New("no AWS credentials configured")
	// ErrInvalidCredentials indicates AWS rejected the supplied credentials.
	ErrInvalidCredentials = errors.New("AWS credentials are invalid or expired")
	// ErrMissingPermissions indicates the AWS identity lacks one or more required permissions.
	ErrMissingPermissions = errors.New("AWS identity is missing required permissions")
)

// CheckMode reports how CheckPermissions verified permissions.
type CheckMode string

const (
	// CheckModeSimulation used iam:SimulatePrincipalPolicy across all required actions.
	CheckModeSimulation CheckMode = "simulation"
	// CheckModeProbe fell back to read-only service API probes because IAM simulation was unavailable.
	CheckModeProbe CheckMode = "probe"
)

// CallerIdentity describes the active AWS caller returned by STS GetCallerIdentity.
type CallerIdentity struct {
	AccountID     string
	Partition     string
	ARN           string
	UserID        string
	SimulationARN string
	IsRoot        bool
	IsAssumedRole bool
}

// MissingAction records one IAM action denied during pre-flight verification.
type MissingAction struct {
	Group  string
	Action string
	Reason string
}

// PreflightReport summarizes identity, mode, warnings, and any missing IAM actions.
type PreflightReport struct {
	Identity CallerIdentity
	Region   string
	Mode     CheckMode
	Missing  []MissingAction
	Warnings []string
}

// ProvisionDeployerOptions configures creating or updating the least-privilege IAM deployer user and key.
type ProvisionDeployerOptions struct {
	Region     string
	UserName   string
	PolicyName string
}

// ProvisionDeployerResult holds the created or updated deployer user, policy, and new access key pair.
type ProvisionDeployerResult struct {
	AccountID       string
	UserName        string
	UserARN         string
	PolicyName      string
	PolicyARN       string
	AccessKeyID     string
	SecretAccessKey string
	PolicyUpdated   bool
}

// ClassifyCredentialError maps AWS SDK credential loading and STS authentication failures to sentinel errors.
func ClassifyCredentialError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrNoCredentials) || errors.Is(err, ErrInvalidCredentials) {
		return err
	}
	if isAPIErrorCode(err,
		"InvalidClientTokenId",
		"SignatureDoesNotMatch",
		"ExpiredToken",
		"ExpiredTokenException",
		"UnrecognizedClientException",
		"AuthFailure",
	) {
		return fmt.Errorf("%w: %v", ErrInvalidCredentials, err)
	}
	if isErrorMessageContaining(err,
		"failed to refresh cached credentials",
		"no ec2 imds role found",
		"unable to retrieve credentials",
		"failed to retrieve credentials",
		"unable to locate credentials",
		"failed to get shared config profile",
		"no credentials",
		"shared config profile",
	) {
		return fmt.Errorf("%w: %v", ErrNoCredentials, err)
	}
	return err
}

// CheckIdentity calls STS GetCallerIdentity and parses the IAM/STS caller ARN.
func CheckIdentity(ctx context.Context, stsClient STSAPI) (CallerIdentity, error) {
	if stsClient == nil {
		return CallerIdentity{}, fmt.Errorf("%w: nil STS client", ErrNoCredentials)
	}
	out, err := stsClient.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return CallerIdentity{}, ClassifyCredentialError(err)
	}
	accountID := strings.TrimSpace(awsclient.ToString(out.Account))
	if accountID == "" {
		return CallerIdentity{}, fmt.Errorf("%w: sts:GetCallerIdentity returned empty account ID", ErrInvalidCredentials)
	}
	arn := strings.TrimSpace(awsclient.ToString(out.Arn))
	userID := strings.TrimSpace(awsclient.ToString(out.UserId))
	id := parseCallerARN(accountID, arn, userID)
	return id, nil
}

func parseCallerARN(accountID, arn, userID string) CallerIdentity {
	id := CallerIdentity{
		AccountID: accountID,
		Partition: "aws",
		ARN:       arn,
		UserID:    userID,
	}
	if arn == "" {
		return id
	}
	parts := strings.SplitN(arn, ":", 6)
	if len(parts) < 6 {
		return id
	}
	if parts[1] != "" {
		id.Partition = parts[1]
	}
	service := parts[2]
	resource := parts[5]

	switch {
	case service == "iam" && resource == "root":
		id.IsRoot = true
	case service == "iam" && (strings.HasPrefix(resource, "user/") || strings.HasPrefix(resource, "role/")):
		id.SimulationARN = arn
	case service == "sts" && strings.HasPrefix(resource, "assumed-role/"):
		id.IsAssumedRole = true
		rest := strings.TrimPrefix(resource, "assumed-role/")
		roleParts := strings.SplitN(rest, "/", 2)
		if roleName := strings.TrimSpace(roleParts[0]); roleName != "" {
			id.SimulationARN = fmt.Sprintf("arn:%s:iam::%s:role/%s", id.Partition, accountID, roleName)
		}
	}
	return id
}

// CheckPermissions verifies the active AWS credentials and checks whether required Hosted Orca actions are allowed.
func CheckPermissions(ctx context.Context, clients Clients, region string) (PreflightReport, error) {
	effectiveRegion := strings.TrimSpace(region)
	if effectiveRegion == "" {
		effectiveRegion = DefaultRegion
	}

	id, err := CheckIdentity(ctx, clients.STS)
	if err != nil {
		return PreflightReport{Region: effectiveRegion}, err
	}

	report := PreflightReport{
		Identity: id,
		Region:   effectiveRegion,
	}

	if id.IsRoot {
		report.Mode = CheckModeProbe
		report.Warnings = append(report.Warnings,
			"Active credentials belong to the AWS root user. Create a least-privilege IAM user via `orca-host aws setup` for safer day-to-day use.",
		)
		return report, nil
	}

	if id.SimulationARN != "" && clients.IAM != nil {
		missing, fallback, simWarnings, simErr := simulateRequiredPermissions(ctx, clients.IAM, id.SimulationARN, effectiveRegion, id.AccountID)
		report.Warnings = append(report.Warnings, simWarnings...)
		if simErr != nil && !fallback {
			return report, simErr
		}
		if !fallback {
			report.Mode = CheckModeSimulation
			report.Missing = missing
			if len(missing) > 0 {
				return report, fmt.Errorf("%w: %d required IAM actions are not allowed", ErrMissingPermissions, len(missing))
			}
			return report, nil
		}
	} else {
		report.Warnings = append(report.Warnings,
			"Caller ARN cannot be simulated directly; using read-only AWS service probes (create/delete actions cannot be pre-verified).",
		)
	}

	report.Mode = CheckModeProbe
	report.Missing = runReadOnlyProbes(ctx, clients)
	if len(report.Missing) > 0 {
		return report, fmt.Errorf("%w: %d probed AWS actions are denied", ErrMissingPermissions, len(report.Missing))
	}
	return report, nil
}

func simulateRequiredPermissions(
	ctx context.Context,
	iamClient IAMAPI,
	policySourceARN string,
	region string,
	accountID string,
) (missing []MissingAction, fallback bool, warnings []string, err error) {
	probes := RequiredPermissionProbes(region, accountID)
	seen := map[string]bool{}

	for _, probe := range probes {
		var marker *string
		for {
			out, simErr := iamClient.SimulatePrincipalPolicy(ctx, &iam.SimulatePrincipalPolicyInput{
				PolicySourceArn: awsString(policySourceARN),
				ActionNames:     probe.Actions,
				ResourceArns:    []string{probe.ResourceARN},
				Marker:          marker,
			})
			if simErr != nil {
				if IsAccessDeniedError(simErr) {
					warnings = append(warnings,
						"Identity lacks iam:SimulatePrincipalPolicy; falling back to read-only AWS service probes (create/delete actions cannot be pre-verified).",
					)
					return nil, true, warnings, nil
				}
				return nil, false, nil, fmt.Errorf("simulate IAM policy for %s: %w", probe.Group, simErr)
			}

			for _, res := range out.EvaluationResults {
				if res.EvalDecision == iamtypes.PolicyEvaluationDecisionTypeAllowed {
					continue
				}
				action := awsclient.ToString(res.EvalActionName)
				key := probe.Group + "|" + action
				if seen[key] {
					continue
				}
				seen[key] = true
				missing = append(missing, MissingAction{
					Group:  probe.Group,
					Action: action,
					Reason: string(res.EvalDecision),
				})
			}

			if !out.IsTruncated || out.Marker == nil || awsclient.ToString(out.Marker) == "" {
				break
			}
			marker = out.Marker
		}
	}

	sortMissingActions(missing)
	return missing, false, warnings, nil
}

func runReadOnlyProbes(ctx context.Context, clients Clients) []MissingAction {
	var missing []MissingAction

	if clients.EC2 != nil {
		if _, err := clients.EC2.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{}); IsAccessDeniedError(err) {
			missing = append(missing, MissingAction{
				Group:  "EC2 (describe)",
				Action: "ec2:DescribeVpcs",
				Reason: "accessDenied",
			})
		}
	}
	if clients.SSM != nil {
		if _, err := clients.SSM.GetParameter(ctx, &ssm.GetParameterInput{Name: awsString(al2023X8664AMIParam)}); IsAccessDeniedError(err) {
			missing = append(missing, MissingAction{
				Group:  "SSM (AMI lookup)",
				Action: "ssm:GetParameter",
				Reason: "accessDenied",
			})
		}
	}
	if clients.IAM != nil {
		if _, err := clients.IAM.GetRole(ctx, &iam.GetRoleInput{RoleName: awsString("hosted-orca-check-host-role")}); IsAccessDeniedError(err) {
			missing = append(missing, MissingAction{
				Group:  "IAM (roles)",
				Action: "iam:GetRole",
				Reason: "accessDenied",
			})
		}
	}
	if clients.DynamoDB != nil {
		if _, err := clients.DynamoDB.DescribeTable(ctx, &dynamodb.DescribeTableInput{TableName: awsString("hosted-orca-check-controller-state")}); IsAccessDeniedError(err) {
			missing = append(missing, MissingAction{
				Group:  "DynamoDB (state table)",
				Action: "dynamodb:DescribeTable",
				Reason: "accessDenied",
			})
		}
	}
	if clients.Lambda != nil {
		if _, err := clients.Lambda.GetFunction(ctx, &lambda.GetFunctionInput{FunctionName: awsString("hosted-orca-check-controller")}); IsAccessDeniedError(err) {
			missing = append(missing, MissingAction{
				Group:  "Lambda (controller function and URL)",
				Action: "lambda:GetFunction",
				Reason: "accessDenied",
			})
		}
	}

	sortMissingActions(missing)
	return missing
}

func sortMissingActions(missing []MissingAction) {
	sort.Slice(missing, func(i, j int) bool {
		if missing[i].Group != missing[j].Group {
			return missing[i].Group < missing[j].Group
		}
		return missing[i].Action < missing[j].Action
	})
}

// ProvisionDeployerUser creates or updates the Hosted Orca IAM user, policy, and access key using admin credentials.
func ProvisionDeployerUser(ctx context.Context, adminClients Clients, opts ProvisionDeployerOptions) (ProvisionDeployerResult, error) {
	if adminClients.STS == nil || adminClients.IAM == nil {
		return ProvisionDeployerResult{}, errors.New("admin STS and IAM clients are required")
	}

	id, err := CheckIdentity(ctx, adminClients.STS)
	if err != nil {
		return ProvisionDeployerResult{}, fmt.Errorf("verify admin AWS credentials: %w", err)
	}

	userName := strings.TrimSpace(opts.UserName)
	if userName == "" {
		userName = DefaultDeployerUserName
	}
	policyName := strings.TrimSpace(opts.PolicyName)
	if policyName == "" {
		policyName = DefaultDeployerPolicyName
	}

	policyDoc, err := RenderDeployerPolicyJSON(opts.Region, id.AccountID)
	if err != nil {
		return ProvisionDeployerResult{}, err
	}

	partition := id.Partition
	if partition == "" {
		partition = "aws"
	}
	policyARN := fmt.Sprintf("arn:%s:iam::%s:policy/%s", partition, id.AccountID, policyName)

	policyUpdated, resolvedPolicyARN, err := ensureDeployerPolicy(ctx, adminClients.IAM, policyARN, policyName, policyDoc)
	if err != nil {
		return ProvisionDeployerResult{}, err
	}

	userARN, err := ensureDeployerUser(ctx, adminClients.IAM, userName, id.AccountID, partition)
	if err != nil {
		return ProvisionDeployerResult{}, err
	}

	if _, err := adminClients.IAM.AttachUserPolicy(ctx, &iam.AttachUserPolicyInput{
		UserName:  awsString(userName),
		PolicyArn: awsString(resolvedPolicyARN),
	}); err != nil {
		return ProvisionDeployerResult{}, WrapAccessDeniedError("attach deployer policy to IAM user "+userName, fmt.Errorf("attach policy %s to user %s: %w", resolvedPolicyARN, userName, err))
	}

	keysOut, err := adminClients.IAM.ListAccessKeys(ctx, &iam.ListAccessKeysInput{
		UserName: awsString(userName),
	})
	if err != nil {
		return ProvisionDeployerResult{}, WrapAccessDeniedError("list access keys for IAM user "+userName, fmt.Errorf("list access keys for %s: %w", userName, err))
	}
	if len(keysOut.AccessKeyMetadata) >= 2 {
		return ProvisionDeployerResult{}, fmt.Errorf("IAM user %s already has %d access keys (AWS limit is 2); delete an unused key in IAM Console or use existing credentials", userName, len(keysOut.AccessKeyMetadata))
	}

	keyOut, err := adminClients.IAM.CreateAccessKey(ctx, &iam.CreateAccessKeyInput{
		UserName: awsString(userName),
	})
	if err != nil {
		return ProvisionDeployerResult{}, WrapAccessDeniedError("create access key for IAM user "+userName, fmt.Errorf("create access key for %s: %w", userName, err))
	}
	if keyOut.AccessKey == nil || awsclient.ToString(keyOut.AccessKey.AccessKeyId) == "" || awsclient.ToString(keyOut.AccessKey.SecretAccessKey) == "" {
		return ProvisionDeployerResult{}, fmt.Errorf("create access key for %s returned incomplete credentials", userName)
	}

	return ProvisionDeployerResult{
		AccountID:       id.AccountID,
		UserName:        userName,
		UserARN:         userARN,
		PolicyName:      policyName,
		PolicyARN:       resolvedPolicyARN,
		AccessKeyID:     awsclient.ToString(keyOut.AccessKey.AccessKeyId),
		SecretAccessKey: awsclient.ToString(keyOut.AccessKey.SecretAccessKey),
		PolicyUpdated:   policyUpdated,
	}, nil
}

func ensureDeployerPolicy(ctx context.Context, iamClient IAMAPI, policyARN, policyName, policyDoc string) (updated bool, resolvedARN string, err error) {
	getOut, err := iamClient.GetPolicy(ctx, &iam.GetPolicyInput{PolicyArn: awsString(policyARN)})
	if err != nil {
		if !isAPIErrorCode(err, "NoSuchEntity", "NoSuchEntityException") {
			return false, "", WrapAccessDeniedError("inspect IAM policy "+policyName, fmt.Errorf("get IAM policy %s: %w", policyARN, err))
		}
		createOut, createErr := iamClient.CreatePolicy(ctx, &iam.CreatePolicyInput{
			PolicyName:     awsString(policyName),
			PolicyDocument: awsString(policyDoc),
			Description:    awsString("Minimal permissions to deploy and manage Hosted Orca on AWS."),
		})
		if createErr != nil {
			return false, "", WrapAccessDeniedError("create IAM policy "+policyName, fmt.Errorf("create IAM policy %s: %w", policyName, createErr))
		}
		if createOut.Policy != nil && awsclient.ToString(createOut.Policy.Arn) != "" {
			return false, awsclient.ToString(createOut.Policy.Arn), nil
		}
		return false, policyARN, nil
	}

	resolved := policyARN
	if getOut.Policy != nil && awsclient.ToString(getOut.Policy.Arn) != "" {
		resolved = awsclient.ToString(getOut.Policy.Arn)
	}

	versionsOut, err := iamClient.ListPolicyVersions(ctx, &iam.ListPolicyVersionsInput{
		PolicyArn: awsString(resolved),
	})
	if err != nil {
		return false, "", WrapAccessDeniedError("list versions for IAM policy "+policyName, fmt.Errorf("list policy versions for %s: %w", resolved, err))
	}
	if len(versionsOut.Versions) >= 5 {
		if delErr := deleteOldestNonDefaultPolicyVersion(ctx, iamClient, resolved, versionsOut.Versions); delErr != nil {
			return false, "", delErr
		}
	}

	if _, err := iamClient.CreatePolicyVersion(ctx, &iam.CreatePolicyVersionInput{
		PolicyArn:      awsString(resolved),
		PolicyDocument: awsString(policyDoc),
		SetAsDefault:   true,
	}); err != nil {
		return false, "", WrapAccessDeniedError("update IAM policy "+policyName, fmt.Errorf("create policy version for %s: %w", resolved, err))
	}
	return true, resolved, nil
}

func deleteOldestNonDefaultPolicyVersion(ctx context.Context, iamClient IAMAPI, policyARN string, versions []iamtypes.PolicyVersion) error {
	var candidates []iamtypes.PolicyVersion
	for _, v := range versions {
		if !v.IsDefaultVersion && awsclient.ToString(v.VersionId) != "" {
			candidates = append(candidates, v)
		}
	}
	if len(candidates) == 0 {
		return fmt.Errorf("IAM policy %s already has 5 versions and none can be removed", policyARN)
	}
	sort.Slice(candidates, func(i, j int) bool {
		ti := awsclient.ToTime(candidates[i].CreateDate)
		tj := awsclient.ToTime(candidates[j].CreateDate)
		if !ti.Equal(tj) {
			return ti.Before(tj)
		}
		return awsclient.ToString(candidates[i].VersionId) < awsclient.ToString(candidates[j].VersionId)
	})
	oldestID := awsclient.ToString(candidates[0].VersionId)
	if _, err := iamClient.DeletePolicyVersion(ctx, &iam.DeletePolicyVersionInput{
		PolicyArn: awsString(policyARN),
		VersionId: awsString(oldestID),
	}); err != nil {
		return WrapAccessDeniedError("prune old IAM policy version", fmt.Errorf("delete policy version %s on %s: %w", oldestID, policyARN, err))
	}
	return nil
}

func ensureDeployerUser(ctx context.Context, iamClient IAMAPI, userName, accountID, partition string) (string, error) {
	getOut, err := iamClient.GetUser(ctx, &iam.GetUserInput{UserName: awsString(userName)})
	if err == nil {
		if getOut.User != nil && awsclient.ToString(getOut.User.Arn) != "" {
			return awsclient.ToString(getOut.User.Arn), nil
		}
		return fmt.Sprintf("arn:%s:iam::%s:user/%s", partition, accountID, userName), nil
	}
	if !isAPIErrorCode(err, "NoSuchEntity", "NoSuchEntityException") {
		return "", WrapAccessDeniedError("inspect IAM user "+userName, fmt.Errorf("get IAM user %s: %w", userName, err))
	}

	createOut, err := iamClient.CreateUser(ctx, &iam.CreateUserInput{
		UserName: awsString(userName),
		Tags: []iamtypes.Tag{
			{Key: awsString("hosted-orca:managed"), Value: awsString("true")},
			{Key: awsString("hosted-orca:role"), Value: awsString("deployer")},
		},
	})
	if err != nil {
		return "", WrapAccessDeniedError("create IAM user "+userName, fmt.Errorf("create IAM user %s: %w", userName, err))
	}
	if createOut.User != nil && awsclient.ToString(createOut.User.Arn) != "" {
		return awsclient.ToString(createOut.User.Arn), nil
	}
	return fmt.Sprintf("arn:%s:iam::%s:user/%s", partition, accountID, userName), nil
}
