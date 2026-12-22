package awsinstaller

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

const (
	// DefaultProfileName is the AWS shared config/credentials profile written by Hosted Orca setup.
	DefaultProfileName = "hosted-orca"
	// DefaultDeployerUserName is the default IAM user created by Guided Setup and CloudFormation.
	DefaultDeployerUserName = "hosted-orca-deployer"
	// DefaultDeployerPolicyName is the default IAM managed policy attached to the deployer user.
	DefaultDeployerPolicyName = "HostedOrcaDeployerPolicy"
	// DefaultCloudFormationStackName is the default stack name for the CloudFormation setup flow.
	DefaultCloudFormationStackName = "hosted-orca-deployer"
)

type iamStatementSpec struct {
	Sid       string
	Actions   []string
	Resources []string
}

// PermissionProbe describes a batch of IAM actions and the concrete sample resource ARN to test via simulation.
type PermissionProbe struct {
	Group       string
	Actions     []string
	ResourceARN string
}

type iamPolicyDocument struct {
	Version   string               `json:"Version"`
	Statement []iamPolicyStatement `json:"Statement"`
}

type iamPolicyStatement struct {
	Sid      string   `json:"Sid"`
	Effect   string   `json:"Effect"`
	Action   []string `json:"Action"`
	Resource any      `json:"Resource"`
}

func deployerStatementSpecs() []iamStatementSpec {
	return []iamStatementSpec{
		{
			Sid: "HostedOrcaEC2Read",
			Actions: []string{
				"ec2:DescribeVpcs",
				"ec2:DescribeSubnets",
				"ec2:DescribeSecurityGroups",
				"ec2:DescribeLaunchTemplates",
				"ec2:DescribeLaunchTemplateVersions",
				"ec2:DescribeInstances",
				"ec2:DescribeVolumes",
			},
			Resources: []string{"*"},
		},
		{
			Sid: "HostedOrcaEC2Manage",
			Actions: []string{
				"ec2:CreateSecurityGroup",
				"ec2:DeleteSecurityGroup",
				"ec2:CreateLaunchTemplate",
				"ec2:CreateLaunchTemplateVersion",
				"ec2:ModifyLaunchTemplate",
				"ec2:DeleteLaunchTemplate",
				"ec2:RunInstances",
				"ec2:StartInstances",
				"ec2:StopInstances",
				"ec2:TerminateInstances",
				"ec2:DeleteVolume",
				"ec2:CreateTags",
			},
			Resources: []string{
				"arn:aws:ec2:{region}:{account}:*/*",
				"arn:aws:ec2:{region}::image/*",
				"arn:aws:ec2:{region}::snapshot/*",
			},
		},
		{
			Sid: "HostedOrcaIAMRoles",
			Actions: []string{
				"iam:GetRole",
				"iam:CreateRole",
				"iam:DeleteRole",
				"iam:TagRole",
				"iam:PutRolePolicy",
				"iam:DeleteRolePolicy",
				"iam:ListRolePolicies",
				"iam:AttachRolePolicy",
				"iam:DetachRolePolicy",
				"iam:ListAttachedRolePolicies",
				"iam:PassRole",
			},
			Resources: []string{
				"arn:aws:iam::{account}:role/*-host-role",
				"arn:aws:iam::{account}:role/*-controller-role",
			},
		},
		{
			Sid: "HostedOrcaIAMInstanceProfiles",
			Actions: []string{
				"iam:GetInstanceProfile",
				"iam:CreateInstanceProfile",
				"iam:DeleteInstanceProfile",
				"iam:TagInstanceProfile",
				"iam:AddRoleToInstanceProfile",
				"iam:RemoveRoleFromInstanceProfile",
			},
			Resources: []string{
				"arn:aws:iam::{account}:instance-profile/*-host-profile",
			},
		},
		{
			Sid: "HostedOrcaLambda",
			Actions: []string{
				"lambda:GetFunction",
				"lambda:GetFunctionConfiguration",
				"lambda:CreateFunction",
				"lambda:UpdateFunctionCode",
				"lambda:UpdateFunctionConfiguration",
				"lambda:DeleteFunction",
				"lambda:GetFunctionUrlConfig",
				"lambda:CreateFunctionUrlConfig",
				"lambda:DeleteFunctionUrlConfig",
				"lambda:AddPermission",
				"lambda:TagResource",
			},
			Resources: []string{
				"arn:aws:lambda:{region}:{account}:function:*-controller",
			},
		},
		{
			Sid: "HostedOrcaDynamoDB",
			Actions: []string{
				"dynamodb:DescribeTable",
				"dynamodb:CreateTable",
				"dynamodb:DeleteTable",
				"dynamodb:TagResource",
			},
			Resources: []string{
				"arn:aws:dynamodb:{region}:{account}:table/*-controller-state",
			},
		},
		{
			Sid: "HostedOrcaSSMParameterRead",
			Actions: []string{
				"ssm:GetParameter",
			},
			Resources: []string{
				"arn:aws:ssm:{region}::parameter/aws/service/ami-amazon-linux-latest/*",
			},
		},
		{
			Sid: "HostedOrcaSSMReadOnly",
			Actions: []string{
				"ssm:DescribeInstanceInformation",
				"ssm:GetCommandInvocation",
			},
			Resources: []string{"*"},
		},
		{
			Sid: "HostedOrcaSSMSessionAndCommands",
			Actions: []string{
				"ssm:SendCommand",
				"ssm:StartSession",
				"ssm:TerminateSession",
			},
			Resources: []string{
				"arn:aws:ec2:{region}:{account}:instance/*",
				"arn:aws:ssm:{region}::document/AWS-RunShellScript",
				"arn:aws:ssm:{region}::document/SSM-SessionManagerRunShell",
				"arn:aws:ssm:{region}::document/AWS-StartInteractiveCommand",
				"arn:aws:ssm:{region}:{account}:session/*",
			},
		},
		{
			Sid: "HostedOrcaSelfCheck",
			Actions: []string{
				"sts:GetCallerIdentity",
				"iam:SimulatePrincipalPolicy",
			},
			Resources: []string{"*"},
		},
	}
}

// RenderDeployerPolicyJSON returns the minimal IAM policy document required to deploy and manage Hosted Orca on AWS.
func RenderDeployerPolicyJSON(region, accountID string) (string, error) {
	regionPattern := strings.TrimSpace(region)
	if regionPattern == "" {
		regionPattern = "*"
	}
	accountPattern := strings.TrimSpace(accountID)
	if accountPattern == "" {
		accountPattern = "*"
	}

	specs := deployerStatementSpecs()
	statements := make([]iamPolicyStatement, 0, len(specs))
	for _, spec := range specs {
		resolved := make([]string, len(spec.Resources))
		for i, res := range spec.Resources {
			res = strings.ReplaceAll(res, "{region}", regionPattern)
			res = strings.ReplaceAll(res, "{account}", accountPattern)
			resolved[i] = res
		}
		var resourceField any = resolved
		if len(resolved) == 1 {
			resourceField = resolved[0]
		}
		statements = append(statements, iamPolicyStatement{
			Sid:      spec.Sid,
			Effect:   "Allow",
			Action:   append([]string(nil), spec.Actions...),
			Resource: resourceField,
		})
	}

	doc := iamPolicyDocument{
		Version:   "2012-10-17",
		Statement: statements,
	}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal IAM policy JSON: %w", err)
	}
	return string(raw) + "\n", nil
}

// RenderCloudFormationTemplateYAML returns the CloudFormation YAML template that creates the deployer user, policy, and access key.
func RenderCloudFormationTemplateYAML() string {
	var b strings.Builder
	b.WriteString("AWSTemplateFormatVersion: '2010-09-09'\n")
	b.WriteString("Description: Hosted Orca AWS deployer IAM user, least-privilege policy, and access key.\n\n")
	b.WriteString("Parameters:\n")
	b.WriteString("  UserName:\n")
	b.WriteString("    Type: String\n")
	b.WriteString("    Default: " + DefaultDeployerUserName + "\n")
	b.WriteString("    Description: Name of the IAM user for Hosted Orca commands.\n")
	b.WriteString("  PolicyName:\n")
	b.WriteString("    Type: String\n")
	b.WriteString("    Default: " + DefaultDeployerPolicyName + "\n")
	b.WriteString("    Description: Name of the IAM managed policy attached to the deployer user.\n")
	b.WriteString("  AllowedRegion:\n")
	b.WriteString("    Type: String\n")
	b.WriteString("    Default: '*'\n")
	b.WriteString("    Description: AWS region for Hosted Orca resources (for example, ap-south-1), or * for all regions.\n\n")
	b.WriteString("Resources:\n")
	b.WriteString("  DeployerUser:\n")
	b.WriteString("    Type: AWS::IAM::User\n")
	b.WriteString("    Properties:\n")
	b.WriteString("      UserName: !Ref UserName\n")
	b.WriteString("      Tags:\n")
	b.WriteString("        - Key: hosted-orca:managed\n")
	b.WriteString("          Value: 'true'\n")
	b.WriteString("        - Key: hosted-orca:role\n")
	b.WriteString("          Value: deployer\n\n")
	b.WriteString("  DeployerPolicy:\n")
	b.WriteString("    Type: AWS::IAM::ManagedPolicy\n")
	b.WriteString("    Properties:\n")
	b.WriteString("      ManagedPolicyName: !Ref PolicyName\n")
	b.WriteString("      Description: Minimal permissions to deploy and manage Hosted Orca on AWS.\n")
	b.WriteString("      Users:\n")
	b.WriteString("        - !Ref DeployerUser\n")
	b.WriteString("      PolicyDocument:\n")
	b.WriteString("        Version: '2012-10-17'\n")
	b.WriteString("        Statement:\n")

	for _, spec := range deployerStatementSpecs() {
		b.WriteString("          - Sid: " + spec.Sid + "\n")
		b.WriteString("            Effect: Allow\n")
		b.WriteString("            Action:\n")
		for _, action := range spec.Actions {
			b.WriteString("              - " + action + "\n")
		}
		if len(spec.Resources) == 1 {
			b.WriteString("            Resource: " + formatCFNResource(spec.Resources[0]) + "\n")
			continue
		}
		b.WriteString("            Resource:\n")
		for _, res := range spec.Resources {
			b.WriteString("              - " + formatCFNResource(res) + "\n")
		}
	}

	b.WriteString("\n  DeployerAccessKey:\n")
	b.WriteString("    Type: AWS::IAM::AccessKey\n")
	b.WriteString("    Properties:\n")
	b.WriteString("      UserName: !Ref UserName\n")
	b.WriteString("    DependsOn: DeployerPolicy\n\n")
	b.WriteString("Outputs:\n")
	b.WriteString("  UserArn:\n")
	b.WriteString("    Description: ARN of the Hosted Orca deployer IAM user.\n")
	b.WriteString("    Value: !GetAtt DeployerUser.Arn\n")
	b.WriteString("  PolicyArn:\n")
	b.WriteString("    Description: ARN of the attached Hosted Orca deployer IAM policy.\n")
	b.WriteString("    Value: !Ref DeployerPolicy\n")
	b.WriteString("  AccessKeyId:\n")
	b.WriteString("    Description: Access key ID to paste into orca-host aws setup.\n")
	b.WriteString("    Value: !Ref DeployerAccessKey\n")
	b.WriteString("  SecretAccessKey:\n")
	b.WriteString("    Description: Secret access key to paste into orca-host aws setup (keep private).\n")
	b.WriteString("    Value: !GetAtt DeployerAccessKey.SecretAccessKey\n")
	return b.String()
}

func formatCFNResource(raw string) string {
	if raw == "*" {
		return "'*'"
	}
	sub := strings.ReplaceAll(raw, "{region}", "${AllowedRegion}")
	sub = strings.ReplaceAll(sub, "{account}", "${AWS::AccountId}")
	if strings.Contains(sub, "${") {
		return "!Sub " + sub
	}
	return "'" + sub + "'"
}

// CloudFormationCreateTemplateConsoleURL returns the AWS Console URL for uploading a local CloudFormation template file.
func CloudFormationCreateTemplateConsoleURL(region string) string {
	r := strings.TrimSpace(region)
	if r == "" {
		r = DefaultRegion
	}
	return fmt.Sprintf("https://%s.console.aws.amazon.com/cloudformation/home?region=%s#/stacks/create/template", r, url.QueryEscape(r))
}

// CloudFormationConsoleURL returns a direct quick-create URL when an S3 template URL is provided, or the upload page URL otherwise.
func CloudFormationConsoleURL(region, s3TemplateURL string) string {
	r := strings.TrimSpace(region)
	if r == "" {
		r = DefaultRegion
	}
	tpl := strings.TrimSpace(s3TemplateURL)
	if tpl == "" {
		return CloudFormationCreateTemplateConsoleURL(r)
	}
	return fmt.Sprintf(
		"https://%s.console.aws.amazon.com/cloudformation/home?region=%s#/stacks/quickcreate?templateURL=%s&stackName=%s",
		r,
		url.QueryEscape(r),
		url.QueryEscape(tpl),
		url.QueryEscape(DefaultCloudFormationStackName),
	)
}

// RequiredPermissionProbes returns the per-resource IAM simulation batches used by pre-flight permission checks.
func RequiredPermissionProbes(region, accountID string) []PermissionProbe {
	r := strings.TrimSpace(region)
	if r == "" {
		r = DefaultRegion
	}
	a := strings.TrimSpace(accountID)
	if a == "" {
		a = "123456789012"
	}

	return []PermissionProbe{
		{
			Group: "EC2 (describe)",
			Actions: []string{
				"ec2:DescribeVpcs",
				"ec2:DescribeSubnets",
				"ec2:DescribeSecurityGroups",
				"ec2:DescribeLaunchTemplates",
				"ec2:DescribeLaunchTemplateVersions",
				"ec2:DescribeInstances",
				"ec2:DescribeVolumes",
			},
			ResourceARN: "*",
		},
		{
			Group: "EC2 (security groups)",
			Actions: []string{
				"ec2:CreateSecurityGroup",
				"ec2:DeleteSecurityGroup",
			},
			ResourceARN: fmt.Sprintf("arn:aws:ec2:%s:%s:security-group/sg-00000000000000000", r, a),
		},
		{
			Group: "EC2 (launch templates)",
			Actions: []string{
				"ec2:CreateLaunchTemplate",
				"ec2:CreateLaunchTemplateVersion",
				"ec2:ModifyLaunchTemplate",
				"ec2:DeleteLaunchTemplate",
			},
			ResourceARN: fmt.Sprintf("arn:aws:ec2:%s:%s:launch-template/lt-00000000000000000", r, a),
		},
		{
			Group: "EC2 (instances and tags)",
			Actions: []string{
				"ec2:RunInstances",
				"ec2:StartInstances",
				"ec2:StopInstances",
				"ec2:TerminateInstances",
				"ec2:CreateTags",
			},
			ResourceARN: fmt.Sprintf("arn:aws:ec2:%s:%s:instance/i-00000000000000000", r, a),
		},
		{
			Group: "EC2 (volumes)",
			Actions: []string{
				"ec2:DeleteVolume",
			},
			ResourceARN: fmt.Sprintf("arn:aws:ec2:%s:%s:volume/vol-00000000000000000", r, a),
		},
		{
			Group: "IAM (roles)",
			Actions: []string{
				"iam:GetRole",
				"iam:CreateRole",
				"iam:DeleteRole",
				"iam:TagRole",
				"iam:PutRolePolicy",
				"iam:DeleteRolePolicy",
				"iam:ListRolePolicies",
				"iam:AttachRolePolicy",
				"iam:DetachRolePolicy",
				"iam:ListAttachedRolePolicies",
				"iam:PassRole",
			},
			ResourceARN: fmt.Sprintf("arn:aws:iam::%s:role/hosted-orca-check-host-role", a),
		},
		{
			Group: "IAM (controller role)",
			Actions: []string{
				"iam:GetRole",
				"iam:CreateRole",
				"iam:PassRole",
			},
			ResourceARN: fmt.Sprintf("arn:aws:iam::%s:role/hosted-orca-check-controller-role", a),
		},
		{
			Group: "IAM (instance profiles)",
			Actions: []string{
				"iam:GetInstanceProfile",
				"iam:CreateInstanceProfile",
				"iam:DeleteInstanceProfile",
				"iam:TagInstanceProfile",
				"iam:AddRoleToInstanceProfile",
				"iam:RemoveRoleFromInstanceProfile",
			},
			ResourceARN: fmt.Sprintf("arn:aws:iam::%s:instance-profile/hosted-orca-check-host-profile", a),
		},
		{
			Group: "Lambda (controller function and URL)",
			Actions: []string{
				"lambda:GetFunction",
				"lambda:GetFunctionConfiguration",
				"lambda:CreateFunction",
				"lambda:UpdateFunctionCode",
				"lambda:UpdateFunctionConfiguration",
				"lambda:DeleteFunction",
				"lambda:GetFunctionUrlConfig",
				"lambda:CreateFunctionUrlConfig",
				"lambda:DeleteFunctionUrlConfig",
				"lambda:AddPermission",
				"lambda:TagResource",
			},
			ResourceARN: fmt.Sprintf("arn:aws:lambda:%s:%s:function:hosted-orca-check-controller", r, a),
		},
		{
			Group: "DynamoDB (state table)",
			Actions: []string{
				"dynamodb:DescribeTable",
				"dynamodb:CreateTable",
				"dynamodb:DeleteTable",
				"dynamodb:TagResource",
			},
			ResourceARN: fmt.Sprintf("arn:aws:dynamodb:%s:%s:table/hosted-orca-check-controller-state", r, a),
		},
		{
			Group: "SSM (AMI lookup)",
			Actions: []string{
				"ssm:GetParameter",
			},
			ResourceARN: fmt.Sprintf("arn:aws:ssm:%s::parameter/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-6.1-x86_64", r),
		},
		{
			Group: "SSM (read status)",
			Actions: []string{
				"ssm:DescribeInstanceInformation",
				"ssm:GetCommandInvocation",
			},
			ResourceARN: "*",
		},
		{
			Group: "SSM (commands and shell sessions)",
			Actions: []string{
				"ssm:SendCommand",
				"ssm:StartSession",
			},
			ResourceARN: fmt.Sprintf("arn:aws:ec2:%s:%s:instance/i-00000000000000000", r, a),
		},
		{
			Group: "SSM (terminate shell sessions)",
			Actions: []string{
				"ssm:TerminateSession",
			},
			ResourceARN: fmt.Sprintf("arn:aws:ssm:%s:%s:session/hosted-orca-check", r, a),
		},
	}
}
