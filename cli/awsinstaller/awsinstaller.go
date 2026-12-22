package awsinstaller

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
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
	"github.com/hosted-orca/cli/config"
	"github.com/hosted-orca/cli/installer"
	"github.com/hosted-orca/cli/manifest"
	"github.com/hosted-orca/cli/pairing"
)

const (
	// DefaultRegion is the default AWS region for Hosted Orca Installations.
	DefaultRegion = "ap-south-1"
	// DefaultInstanceType is the default x86_64 EC2 instance type for the Orca Host.
	DefaultInstanceType = "t3.medium"
	// DefaultHostVolumeGB is the default Host State EBS volume size in GiB.
	DefaultHostVolumeGB = 20
	// DefaultHostImage is the default container image run on the EC2 Orca Host.
	DefaultHostImage = config.DefaultHostImage

	al2023X8664AMIParam      = "/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-default-x86_64"
	dataVolumeDeviceName     = "/dev/xvdf"
	hostStateConfigDir       = "/data/home/.config/orca-host"
	toolchainFingerprintPath = hostStateConfigDir + "/toolchain-fingerprint"
	toolchainDockerfilePath  = hostStateConfigDir + "/Dockerfile.toolchain"
	hostImagePointerPath     = hostStateConfigDir + "/image"
	ssmManagedInstancePolicy = "arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore"
	controllerPolicyName     = "hosted-orca-controller-policy"
	tagKeyInstallation       = "HostedOrcaInstallation"
	tagKeyRole               = "HostedOrcaRole"
)

var (
	validAWSRegionPattern    = regexp.MustCompile(`^[a-z]{2}-[a-z-]+-[0-9]+$`)
	validInstanceTypePattern = regexp.MustCompile(`^[a-z0-9-]+\.[a-z0-9-]+$`)
	validInstallNamePattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*[a-z0-9]$|^[a-z0-9]$`)
	arm64InstancePrefixes    = []string{
		"a1.", "t4g.", "c6g.", "c6gd.", "c6gn.", "c7g.", "c7gd.", "c7gn.", "c8g.", "c8gn.",
		"m6g.", "m6gd.", "m7g.", "m7gd.", "m8g.", "r6g.", "r6gd.", "r7g.", "r7gd.", "r8g.",
		"x2gd.", "im4gn.", "is4gen.",
	}
)

// Options configures an AWS Installation deployment.
type Options struct {
	InstallationName  string
	Region            string
	InstanceType      string
	HostVolumeSizeGB  int
	ExistingHostID    string
	RepoRoot          string
	HostImage         string
	ControllerZipPath string
	GitHubPAT         string
	HostSecrets       map[string]string
	SkipHostBootstrap bool
	Manifest          *manifest.Manifest
}

// Dependencies holds the AWS clients, runner, and I/O streams used by Run.
type Dependencies struct {
	Clients       Clients
	Runner        installer.CommandRunner
	In            io.Reader
	Out           io.Writer
	PollInterval  time.Duration
	PollTimeout   time.Duration
	RetryInterval time.Duration
}

// SetupResult holds the provisioned AWS resource identifiers and pairing details.
type SetupResult struct {
	InstallationName string
	Region           string
	AccountID        string
	ControllerApp    string
	ControllerURL    string
	HostApp          string
	HostID           string
	HostVolumeID     string
	InstanceType     string
	DynamoTable      string
	LaunchTemplateID string
	SecurityGroupID  string
	ControllerRole   string
	HostRole         string
	HostProfile      string
	PairingCode      string
	PairingPayload   string
	OrcaPairingURL   string
}

// ValidateRegion checks that region is a valid AWS region name (defaulting to ap-south-1).
func ValidateRegion(region string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(region))
	if normalized == "" {
		return DefaultRegion, nil
	}
	if !validAWSRegionPattern.MatchString(normalized) {
		return "", fmt.Errorf("invalid AWS region %q (expected format such as ap-south-1 or us-east-1)", region)
	}
	return normalized, nil
}

// ValidateInstanceType ensures instanceType is a valid x86_64 EC2 instance type.
func ValidateInstanceType(instanceType string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(instanceType))
	if normalized == "" {
		return DefaultInstanceType, nil
	}
	if !validInstanceTypePattern.MatchString(normalized) {
		return "", fmt.Errorf("invalid EC2 instance type %q", instanceType)
	}
	for _, prefix := range arm64InstancePrefixes {
		if strings.HasPrefix(normalized, prefix) {
			return "", fmt.Errorf("instance type %q uses ARM64; Orca Host requires an x86_64 instance type (for example %s)", instanceType, DefaultInstanceType)
		}
	}
	return normalized, nil
}

// Run provisions or updates an AWS Installation end-to-end.
func Run(ctx context.Context, deps Dependencies, opts Options) (SetupResult, error) {
	if deps.Clients.STS == nil || deps.Clients.IAM == nil || deps.Clients.DynamoDB == nil ||
		deps.Clients.EC2 == nil || deps.Clients.SSM == nil || deps.Clients.Lambda == nil {
		return SetupResult{}, errors.New("all AWS service clients are required")
	}
	out := deps.Out
	if out == nil {
		out = io.Discard
	}

	instName := strings.TrimSpace(opts.InstallationName)
	if instName == "" || !validInstallNamePattern.MatchString(instName) {
		return SetupResult{}, fmt.Errorf("invalid Installation name %q", opts.InstallationName)
	}
	region, err := ValidateRegion(opts.Region)
	if err != nil {
		return SetupResult{}, err
	}
	instanceType, err := ValidateInstanceType(opts.InstanceType)
	if err != nil {
		return SetupResult{}, err
	}
	hostVolumeGB := opts.HostVolumeSizeGB
	if hostVolumeGB == 0 {
		hostVolumeGB = DefaultHostVolumeGB
	}
	if hostVolumeGB < 0 {
		return SetupResult{}, fmt.Errorf("invalid Orca Host EBS volume size %d GB: must be positive", opts.HostVolumeSizeGB)
	}
	hostImage := strings.TrimSpace(opts.HostImage)
	if hostImage == "" {
		hostImage = DefaultHostImage
	}

	pollInterval := deps.PollInterval
	if pollInterval <= 0 {
		pollInterval = 2 * time.Second
	}
	pollTimeout := deps.PollTimeout
	if pollTimeout <= 0 {
		pollTimeout = 5 * time.Minute
	}
	retryInterval := deps.RetryInterval
	if retryInterval <= 0 {
		retryInterval = 2 * time.Second
	}

	idOut, err := deps.Clients.STS.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		classified := ClassifyCredentialError(err)
		return SetupResult{}, WrapAccessDeniedError("verify AWS credentials (sts:GetCallerIdentity)", fmt.Errorf("verify AWS credentials (sts:GetCallerIdentity): %w", classified))
	}
	accountID := awsclient.ToString(idOut.Account)
	if accountID == "" {
		return SetupResult{}, errors.New("sts:GetCallerIdentity returned empty AWS account ID")
	}

	hostSecrets := cloneStringMap(opts.HostSecrets)
	if pat := strings.TrimSpace(opts.GitHubPAT); pat != "" {
		hostSecrets["GH_TOKEN"] = pat
	}
	if !opts.SkipHostBootstrap && hostSecrets["GH_TOKEN"] == "" && deps.In != nil {
		pat, err := promptGitHubPAT(deps.In, out)
		if err != nil {
			return SetupResult{}, err
		}
		if pat != "" {
			hostSecrets["GH_TOKEN"] = pat
		}
	}

	tableName := instName + "-controller-state"
	functionName := instName + "-controller"
	controllerRoleName := instName + "-controller-role"
	hostRoleName := instName + "-host-role"
	hostProfileName := instName + "-host-profile"
	sgName := instName + "-host-sg"
	ltName := instName + "-host-lt"
	hostName := instName + "-host"

	fmt.Fprintf(out, "Provisioning AWS Installation %s in %s (account %s)...\n", instName, region, accountID)

	if err := ensureDynamoTable(ctx, deps.Clients.DynamoDB, tableName, instName, pollInterval, pollTimeout); err != nil {
		return SetupResult{}, WrapAccessDeniedError("create DynamoDB state table "+tableName, err)
	}
	if err := ensureHostIAM(ctx, deps.Clients.IAM, instName, hostRoleName, hostProfileName); err != nil {
		return SetupResult{}, WrapAccessDeniedError("configure Host IAM role and profile", err)
	}
	sgID, err := ensureSecurityGroup(ctx, deps.Clients.EC2, instName, sgName)
	if err != nil {
		return SetupResult{}, WrapAccessDeniedError("configure EC2 Security Group", err)
	}
	amiID, err := resolveAL2023AMI(ctx, deps.Clients.SSM)
	if err != nil {
		return SetupResult{}, WrapAccessDeniedError("resolve Amazon Linux 2023 AMI parameter", err)
	}
	ltID, err := ensureLaunchTemplate(ctx, deps.Clients.EC2, instName, ltName, amiID, instanceType, sgID, hostProfileName, hostImage)
	if err != nil {
		return SetupResult{}, WrapAccessDeniedError("configure EC2 Launch Template", err)
	}

	hostID, volumeID, err := ensureEC2Host(ctx, deps.Clients.EC2, instName, opts.ExistingHostID, ltID, hostVolumeGB, pollInterval, pollTimeout, retryInterval)
	if err != nil {
		return SetupResult{}, WrapAccessDeniedError("launch EC2 Orca Host", err)
	}
	fmt.Fprintf(out, "Orca Host EC2 instance %s is running with Host State volume %s.\n", hostID, volumeID)

	if err := waitForSSMAndContainer(ctx, deps.Clients.SSM, out, hostID, pollInterval, pollTimeout); err != nil {
		return SetupResult{}, WrapAccessDeniedError("wait for EC2 SSM session", err)
	}

	rebuilt, err := provisionToolchainOnHost(ctx, deps.Clients.SSM, out, hostID, hostImage, opts.Manifest, pollInterval, pollTimeout)
	if err != nil {
		return SetupResult{}, WrapAccessDeniedError("provision Orca Host toolchain on EC2", err)
	}

	controllerRoleARN, err := ensureControllerIAMRole(ctx, deps.Clients.IAM, region, accountID, instName, functionName, tableName, controllerRoleName, hostRoleName)
	if err != nil {
		return SetupResult{}, WrapAccessDeniedError("configure Controller IAM role", err)
	}

	zipBytes, err := loadOrBuildControllerZip(ctx, deps.Runner, opts.ControllerZipPath, opts.RepoRoot)
	if err != nil {
		return SetupResult{}, err
	}

	pairingSecret, pairingSecretHash, err := pairing.NewSecret()
	if err != nil {
		return SetupResult{}, err
	}

	envVars := map[string]string{
		"HOST_PROVIDER":                  "aws",
		"ORCA_INSTALLATION_NAME":         instName,
		"AWS_DYNAMODB_TABLE":             tableName,
		"AWS_LAUNCH_TEMPLATE_ID":         ltID,
		"ORCA_HOST_ID":                   hostID,
		"ORCA_VOLUME_ID":                 volumeID,
		"ORCA_VOLUME_SIZE_GB":            strconv.Itoa(hostVolumeGB),
		"CONTROLLER_PAIRING_SECRET_HASH": pairingSecretHash,
	}

	controllerURL, err := ensureLambdaController(
		ctx,
		deps.Clients.Lambda,
		out,
		instName,
		functionName,
		controllerRoleARN,
		zipBytes,
		envVars,
		pollInterval,
		pollTimeout,
		retryInterval,
	)
	if err != nil {
		return SetupResult{}, WrapAccessDeniedError("deploy Controller Lambda function", err)
	}

	pairingPayload, err := pairing.FormatPayload(controllerURL, pairingSecret)
	if err != nil {
		return SetupResult{}, err
	}
	if err := printControllerPairing(out, controllerURL, pairingSecret, pairingPayload); err != nil {
		return SetupResult{}, err
	}

	var orcaPairingURL string
	if !opts.SkipHostBootstrap {
		orcaPairingURL, err = bootstrapAWSHost(ctx, deps.Clients.SSM, out, hostID, hostSecrets, rebuilt, pollInterval, pollTimeout)
		if err != nil {
			return SetupResult{}, WrapAccessDeniedError("bootstrap Orca Host on EC2", err)
		}
	}

	if opts.Manifest != nil {
		if err := applyConfigurationOnHost(ctx, deps.Clients.SSM, out, hostID, opts.Manifest, pollInterval, pollTimeout); err != nil {
			return SetupResult{}, WrapAccessDeniedError("apply manifest Configuration on Orca Host", err)
		}
	}

	return SetupResult{
		InstallationName: instName,
		Region:           region,
		AccountID:        accountID,
		ControllerApp:    functionName,
		ControllerURL:    controllerURL,
		HostApp:          hostName,
		HostID:           hostID,
		HostVolumeID:     volumeID,
		InstanceType:     instanceType,
		DynamoTable:      tableName,
		LaunchTemplateID: ltID,
		SecurityGroupID:  sgID,
		ControllerRole:   controllerRoleName,
		HostRole:         hostRoleName,
		HostProfile:      hostProfileName,
		PairingCode:      pairingSecret,
		PairingPayload:   pairingPayload,
		OrcaPairingURL:   orcaPairingURL,
	}, nil
}

func promptGitHubPAT(in io.Reader, out io.Writer) (string, error) {
	fmt.Fprintln(out, "Create a fine-grained GitHub PAT for selected repositories with Contents (read/write) and Pull requests (read/write):")
	fmt.Fprintln(out, "https://github.com/settings/personal-access-tokens/new?name=hosted-orca-host&contents=write&pull_requests=write")
	fmt.Fprint(out, "Enter fine-grained GitHub PAT (leave empty to skip): ")
	reader := bufio.NewReader(in)
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read GitHub PAT: %w", err)
	}
	return strings.TrimSpace(line), nil
}

func ensureDynamoTable(
	ctx context.Context,
	client DynamoDBAPI,
	tableName string,
	instName string,
	pollInterval time.Duration,
	pollTimeout time.Duration,
) error {
	descOut, err := client.DescribeTable(ctx, &dynamodb.DescribeTableInput{
		TableName: awsString(tableName),
	})
	if err != nil {
		if !isAPIErrorCode(err, "ResourceNotFoundException") {
			return fmt.Errorf("describe DynamoDB table %s: %w", tableName, err)
		}
		_, createErr := client.CreateTable(ctx, &dynamodb.CreateTableInput{
			TableName: awsString(tableName),
			AttributeDefinitions: []ddbtypes.AttributeDefinition{{
				AttributeName: awsString("pk"),
				AttributeType: ddbtypes.ScalarAttributeTypeS,
			}},
			KeySchema: []ddbtypes.KeySchemaElement{{
				AttributeName: awsString("pk"),
				KeyType:       ddbtypes.KeyTypeHash,
			}},
			BillingMode: ddbtypes.BillingModePayPerRequest,
			Tags: []ddbtypes.Tag{
				{Key: awsString(tagKeyInstallation), Value: awsString(instName)},
			},
		})
		if createErr != nil && !isAPIErrorCode(createErr, "ResourceInUseException") {
			return fmt.Errorf("create DynamoDB table %s: %w", tableName, createErr)
		}
	} else if descOut.Table != nil && descOut.Table.TableStatus == ddbtypes.TableStatusActive {
		return nil
	}

	deadline := time.Now().Add(pollTimeout)
	for {
		out, descErr := client.DescribeTable(ctx, &dynamodb.DescribeTableInput{
			TableName: awsString(tableName),
		})
		if descErr == nil && out.Table != nil && out.Table.TableStatus == ddbtypes.TableStatusActive {
			return nil
		}
		if time.Now().After(deadline) {
			if descErr != nil {
				return fmt.Errorf("wait for DynamoDB table %s: %w", tableName, descErr)
			}
			return fmt.Errorf("timed out waiting for DynamoDB table %s to become ACTIVE", tableName)
		}
		if err := sleepWithContext(ctx, pollInterval); err != nil {
			return err
		}
	}
}

func ensureHostIAM(ctx context.Context, client IAMAPI, instName, roleName, profileName string) error {
	trustPolicy := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"ec2.amazonaws.com"},"Action":"sts:AssumeRole"}]}`
	_, err := client.GetRole(ctx, &iam.GetRoleInput{RoleName: awsString(roleName)})
	if err != nil {
		if !isAPIErrorCode(err, "NoSuchEntity", "NoSuchEntityException") {
			return fmt.Errorf("get IAM role %s: %w", roleName, err)
		}
		_, createErr := client.CreateRole(ctx, &iam.CreateRoleInput{
			RoleName:                 awsString(roleName),
			AssumeRolePolicyDocument: awsString(trustPolicy),
			Description:              awsString("Hosted Orca EC2 host role for SSM management"),
			Tags: []iamtypes.Tag{
				{Key: awsString(tagKeyInstallation), Value: awsString(instName)},
			},
		})
		if createErr != nil && !isAPIErrorCode(createErr, "EntityAlreadyExists", "EntityAlreadyExistsException") {
			return fmt.Errorf("create IAM role %s: %w", roleName, createErr)
		}
	}

	if _, err := client.AttachRolePolicy(ctx, &iam.AttachRolePolicyInput{
		RoleName:  awsString(roleName),
		PolicyArn: awsString(ssmManagedInstancePolicy),
	}); err != nil {
		return fmt.Errorf("attach SSM policy to IAM role %s: %w", roleName, err)
	}

	var existingRoles []iamtypes.Role
	profOut, err := client.GetInstanceProfile(ctx, &iam.GetInstanceProfileInput{
		InstanceProfileName: awsString(profileName),
	})
	if err != nil {
		if !isAPIErrorCode(err, "NoSuchEntity", "NoSuchEntityException") {
			return fmt.Errorf("get IAM instance profile %s: %w", profileName, err)
		}
		_, createErr := client.CreateInstanceProfile(ctx, &iam.CreateInstanceProfileInput{
			InstanceProfileName: awsString(profileName),
			Tags: []iamtypes.Tag{
				{Key: awsString(tagKeyInstallation), Value: awsString(instName)},
			},
		})
		if createErr != nil && !isAPIErrorCode(createErr, "EntityAlreadyExists", "EntityAlreadyExistsException") {
			return fmt.Errorf("create IAM instance profile %s: %w", profileName, createErr)
		}
	} else if profOut.InstanceProfile != nil {
		existingRoles = profOut.InstanceProfile.Roles
	}

	hasRole := false
	for _, r := range existingRoles {
		if awsclient.ToString(r.RoleName) == roleName {
			hasRole = true
			break
		}
	}
	if !hasRole {
		if _, err := client.AddRoleToInstanceProfile(ctx, &iam.AddRoleToInstanceProfileInput{
			InstanceProfileName: awsString(profileName),
			RoleName:            awsString(roleName),
		}); err != nil && !isAPIErrorCode(err, "LimitExceeded", "LimitExceededException") {
			return fmt.Errorf("attach IAM role %s to instance profile %s: %w", roleName, profileName, err)
		}
	}
	return nil
}

func ensureSecurityGroup(ctx context.Context, client EC2API, instName, sgName string) (string, error) {
	vpcsOut, err := client.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{
		Filters: []ec2types.Filter{{
			Name:   awsString("is-default"),
			Values: []string{"true"},
		}},
	})
	if err != nil {
		return "", fmt.Errorf("describe default VPC: %w", err)
	}
	var vpcID string
	if len(vpcsOut.Vpcs) > 0 {
		vpcID = awsclient.ToString(vpcsOut.Vpcs[0].VpcId)
	}
	if vpcID == "" {
		allVpcs, allErr := client.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{})
		if allErr != nil {
			return "", fmt.Errorf("describe VPCs: %w", allErr)
		}
		if len(allVpcs.Vpcs) == 0 {
			return "", errors.New("no VPC found in this AWS region; create a default VPC first (`aws ec2 create-default-vpc`)")
		}
		vpcID = awsclient.ToString(allVpcs.Vpcs[0].VpcId)
	}

	sgOut, err := client.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{
		Filters: []ec2types.Filter{
			{Name: awsString("vpc-id"), Values: []string{vpcID}},
			{Name: awsString("group-name"), Values: []string{sgName}},
		},
	})
	if err != nil {
		return "", fmt.Errorf("describe security group %s: %w", sgName, err)
	}
	if len(sgOut.SecurityGroups) > 0 {
		return awsclient.ToString(sgOut.SecurityGroups[0].GroupId), nil
	}

	createOut, err := client.CreateSecurityGroup(ctx, &ec2.CreateSecurityGroupInput{
		GroupName:   awsString(sgName),
		Description: awsString("Hosted Orca default-deny inbound Security Group"),
		VpcId:       awsString(vpcID),
		TagSpecifications: []ec2types.TagSpecification{{
			ResourceType: ec2types.ResourceTypeSecurityGroup,
			Tags:         installationTags(instName, sgName, "host-sg"),
		}},
	})
	if err != nil {
		return "", fmt.Errorf("create security group %s: %w", sgName, err)
	}
	sgID := awsclient.ToString(createOut.GroupId)
	if sgID == "" {
		return "", fmt.Errorf("create security group %s: empty group ID", sgName)
	}
	return sgID, nil
}

func resolveAL2023AMI(ctx context.Context, client SSMAPI) (string, error) {
	out, err := client.GetParameter(ctx, &ssm.GetParameterInput{
		Name: awsString(al2023X8664AMIParam),
	})
	if err != nil {
		return "", fmt.Errorf("resolve Amazon Linux 2023 AMI via SSM %s: %w", al2023X8664AMIParam, err)
	}
	if out.Parameter == nil || strings.TrimSpace(awsclient.ToString(out.Parameter.Value)) == "" {
		return "", fmt.Errorf("SSM parameter %s returned empty AMI ID", al2023X8664AMIParam)
	}
	return strings.TrimSpace(awsclient.ToString(out.Parameter.Value)), nil
}

func ensureLaunchTemplate(
	ctx context.Context,
	client EC2API,
	instName string,
	ltName string,
	amiID string,
	instanceType string,
	sgID string,
	hostProfileName string,
	hostImage string,
) (string, error) {
	userDataB64 := base64.StdEncoding.EncodeToString([]byte(renderEC2UserData(hostImage)))
	ltData := &ec2types.RequestLaunchTemplateData{
		ImageId:          awsString(amiID),
		InstanceType:     ec2types.InstanceType(instanceType),
		SecurityGroupIds: []string{sgID},
		IamInstanceProfile: &ec2types.LaunchTemplateIamInstanceProfileSpecificationRequest{
			Name: awsString(hostProfileName),
		},
		UserData: awsString(userDataB64),
		BlockDeviceMappings: []ec2types.LaunchTemplateBlockDeviceMappingRequest{{
			DeviceName: awsString("/dev/xvda"),
			Ebs: &ec2types.LaunchTemplateEbsBlockDeviceRequest{
				VolumeSize:          awsclient.Int32(20),
				VolumeType:          ec2types.VolumeTypeGp3,
				Encrypted:           awsclient.Bool(true),
				DeleteOnTermination: awsclient.Bool(true),
			},
		}},
		TagSpecifications: []ec2types.LaunchTemplateTagSpecificationRequest{
			{
				ResourceType: ec2types.ResourceTypeInstance,
				Tags:         installationTags(instName, instName+"-host", "host"),
			},
			{
				ResourceType: ec2types.ResourceTypeVolume,
				Tags:         installationTags(instName, instName+"-host-vol", "host"),
			},
		},
	}

	descOut, err := client.DescribeLaunchTemplates(ctx, &ec2.DescribeLaunchTemplatesInput{
		LaunchTemplateNames: []string{ltName},
	})
	if err != nil {
		if !isAPIErrorCode(err, "InvalidLaunchTemplateName.NotFoundException") {
			return "", fmt.Errorf("describe launch template %s: %w", ltName, err)
		}
		createOut, createErr := client.CreateLaunchTemplate(ctx, &ec2.CreateLaunchTemplateInput{
			LaunchTemplateName: awsString(ltName),
			LaunchTemplateData: ltData,
			TagSpecifications: []ec2types.TagSpecification{{
				ResourceType: ec2types.ResourceTypeLaunchTemplate,
				Tags:         installationTags(instName, ltName, "host-launch-template"),
			}},
		})
		if createErr != nil {
			return "", fmt.Errorf("create launch template %s: %w", ltName, createErr)
		}
		if createOut.LaunchTemplate == nil || awsclient.ToString(createOut.LaunchTemplate.LaunchTemplateId) == "" {
			return "", fmt.Errorf("create launch template %s: empty ID", ltName)
		}
		return awsclient.ToString(createOut.LaunchTemplate.LaunchTemplateId), nil
	}

	if len(descOut.LaunchTemplates) == 0 {
		return "", fmt.Errorf("describe launch template %s returned empty result", ltName)
	}
	ltID := awsclient.ToString(descOut.LaunchTemplates[0].LaunchTemplateId)
	if _, err := client.CreateLaunchTemplateVersion(ctx, &ec2.CreateLaunchTemplateVersionInput{
		LaunchTemplateId:   awsString(ltID),
		LaunchTemplateData: ltData,
	}); err != nil {
		return "", fmt.Errorf("create launch template version for %s: %w", ltName, err)
	}
	if _, err := client.ModifyLaunchTemplate(ctx, &ec2.ModifyLaunchTemplateInput{
		LaunchTemplateId: awsString(ltID),
		DefaultVersion:   awsString("$Latest"),
	}); err != nil {
		return "", fmt.Errorf("set default version on launch template %s: %w", ltName, err)
	}
	return ltID, nil
}

func ensureEC2Host(
	ctx context.Context,
	client EC2API,
	instName string,
	existingHostID string,
	ltID string,
	hostVolumeGB int,
	pollInterval time.Duration,
	pollTimeout time.Duration,
	retryInterval time.Duration,
) (string, string, error) {
	inst, found, err := findExistingHostInstance(ctx, client, instName, existingHostID)
	if err != nil {
		return "", "", err
	}

	if !found {
		var runOut *ec2.RunInstancesOutput
		err := retryOnTransientIAM(ctx, retryInterval, 8, func() error {
			var runErr error
			runOut, runErr = client.RunInstances(ctx, &ec2.RunInstancesInput{
				MinCount: awsclient.Int32(1),
				MaxCount: awsclient.Int32(1),
				LaunchTemplate: &ec2types.LaunchTemplateSpecification{
					LaunchTemplateId: awsString(ltID),
					Version:          awsString("$Latest"),
				},
				BlockDeviceMappings: []ec2types.BlockDeviceMapping{{
					DeviceName: awsString(dataVolumeDeviceName),
					Ebs: &ec2types.EbsBlockDevice{
						VolumeSize:          awsclient.Int32(int32(hostVolumeGB)),
						VolumeType:          ec2types.VolumeTypeGp3,
						Encrypted:           awsclient.Bool(true),
						DeleteOnTermination: awsclient.Bool(false),
					},
				}},
				TagSpecifications: []ec2types.TagSpecification{
					{
						ResourceType: ec2types.ResourceTypeInstance,
						Tags:         installationTags(instName, instName+"-host", "host"),
					},
					{
						ResourceType: ec2types.ResourceTypeVolume,
						Tags:         installationTags(instName, instName+"-host-data", "host-state"),
					},
				},
			})
			return runErr
		})
		if err != nil {
			return "", "", fmt.Errorf("launch EC2 Orca Host: %w", err)
		}
		if len(runOut.Instances) == 0 || awsclient.ToString(runOut.Instances[0].InstanceId) == "" {
			return "", "", errors.New("RunInstances returned empty instance ID")
		}
		inst = runOut.Instances[0]
	} else if inst.State != nil {
		switch inst.State.Name {
		case ec2types.InstanceStateNameStopped:
			if _, err := client.StartInstances(ctx, &ec2.StartInstancesInput{
				InstanceIds: []string{awsclient.ToString(inst.InstanceId)},
			}); err != nil {
				return "", "", fmt.Errorf("start stopped EC2 Orca Host %s: %w", awsclient.ToString(inst.InstanceId), err)
			}
		case ec2types.InstanceStateNameStopping:
			if _, err := waitForEC2State(ctx, client, awsclient.ToString(inst.InstanceId), ec2types.InstanceStateNameStopped, pollInterval, pollTimeout); err != nil {
				return "", "", err
			}
			if _, err := client.StartInstances(ctx, &ec2.StartInstancesInput{
				InstanceIds: []string{awsclient.ToString(inst.InstanceId)},
			}); err != nil {
				return "", "", fmt.Errorf("start EC2 Orca Host %s: %w", awsclient.ToString(inst.InstanceId), err)
			}
		}
	}

	hostID := awsclient.ToString(inst.InstanceId)
	runningInst, err := waitForEC2State(ctx, client, hostID, ec2types.InstanceStateNameRunning, pollInterval, pollTimeout)
	if err != nil {
		return "", "", err
	}

	volumeID := extractDataVolumeID(runningInst)
	if volumeID == "" {
		return "", "", fmt.Errorf("EC2 instance %s is missing %s Host State EBS volume", hostID, dataVolumeDeviceName)
	}

	_, _ = client.CreateTags(ctx, &ec2.CreateTagsInput{
		Resources: []string{volumeID},
		Tags:      installationTags(instName, instName+"-host-data", "host-state"),
	})

	return hostID, volumeID, nil
}

func findExistingHostInstance(ctx context.Context, client EC2API, instName, existingHostID string) (ec2types.Instance, bool, error) {
	if trimmed := strings.TrimSpace(existingHostID); trimmed != "" {
		out, err := client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
			InstanceIds: []string{trimmed},
		})
		if err == nil {
			for _, res := range out.Reservations {
				for _, inst := range res.Instances {
					if inst.State != nil &&
						inst.State.Name != ec2types.InstanceStateNameTerminated &&
						inst.State.Name != ec2types.InstanceStateNameShuttingDown {
						return inst, true, nil
					}
				}
			}
		} else if !isAPIErrorCode(err, "InvalidInstanceID.NotFound") {
			return ec2types.Instance{}, false, fmt.Errorf("describe EC2 instance %s: %w", trimmed, err)
		}
	}

	out, err := client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
		Filters: []ec2types.Filter{
			{Name: awsString("tag:" + tagKeyInstallation), Values: []string{instName}},
			{Name: awsString("instance-state-name"), Values: []string{"pending", "running", "stopping", "stopped"}},
		},
	})
	if err != nil {
		return ec2types.Instance{}, false, fmt.Errorf("search EC2 instances for %s: %w", instName, err)
	}
	for _, res := range out.Reservations {
		for _, inst := range res.Instances {
			return inst, true, nil
		}
	}
	return ec2types.Instance{}, false, nil
}

func waitForEC2State(
	ctx context.Context,
	client EC2API,
	hostID string,
	want ec2types.InstanceStateName,
	pollInterval time.Duration,
	pollTimeout time.Duration,
) (ec2types.Instance, error) {
	deadline := time.Now().Add(pollTimeout)
	for {
		out, err := client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
			InstanceIds: []string{hostID},
		})
		if err == nil {
			for _, res := range out.Reservations {
				for _, inst := range res.Instances {
					if inst.State != nil && inst.State.Name == want {
						if want != ec2types.InstanceStateNameRunning || extractDataVolumeID(inst) != "" {
							return inst, nil
						}
					}
					if inst.State != nil && (inst.State.Name == ec2types.InstanceStateNameTerminated || inst.State.Name == ec2types.InstanceStateNameShuttingDown) && want != ec2types.InstanceStateNameTerminated {
						return ec2types.Instance{}, fmt.Errorf("EC2 instance %s entered state %s", hostID, inst.State.Name)
					}
				}
			}
		}
		if time.Now().After(deadline) {
			if err != nil {
				return ec2types.Instance{}, fmt.Errorf("wait for EC2 instance %s (%s): %w", hostID, want, err)
			}
			return ec2types.Instance{}, fmt.Errorf("timed out waiting for EC2 instance %s to reach %s", hostID, want)
		}
		if err := sleepWithContext(ctx, pollInterval); err != nil {
			return ec2types.Instance{}, err
		}
	}
}

func extractDataVolumeID(inst ec2types.Instance) string {
	for _, bdm := range inst.BlockDeviceMappings {
		dev := awsclient.ToString(bdm.DeviceName)
		if (dev == dataVolumeDeviceName || dev == "/dev/sdf") && bdm.Ebs != nil {
			return awsclient.ToString(bdm.Ebs.VolumeId)
		}
	}
	return ""
}

func waitForSSMAndContainer(
	ctx context.Context,
	ssmClient SSMAPI,
	out io.Writer,
	hostID string,
	pollInterval time.Duration,
	pollTimeout time.Duration,
) error {
	fmt.Fprintln(out, "Waiting for SSM Agent on Orca Host...")
	deadline := time.Now().Add(pollTimeout)
	for {
		infoOut, err := ssmClient.DescribeInstanceInformation(ctx, &ssm.DescribeInstanceInformationInput{
			Filters: []ssmtypes.InstanceInformationStringFilter{{
				Key:    awsString("InstanceIds"),
				Values: []string{hostID},
			}},
		})
		if err == nil {
			online := false
			for _, info := range infoOut.InstanceInformationList {
				if awsclient.ToString(info.InstanceId) == hostID && info.PingStatus == ssmtypes.PingStatusOnline {
					online = true
					break
				}
			}
			if online {
				break
			}
		}
		if time.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("wait for SSM Agent on %s: %w", hostID, err)
			}
			return fmt.Errorf("timed out waiting for SSM Agent on %s to come online", hostID)
		}
		if err := sleepWithContext(ctx, pollInterval); err != nil {
			return err
		}
	}

	return waitForContainerRunning(ctx, ssmClient, out, hostID, pollInterval, pollTimeout)
}

func waitForContainerRunning(
	ctx context.Context,
	ssmClient SSMAPI,
	out io.Writer,
	hostID string,
	pollInterval time.Duration,
	pollTimeout time.Duration,
) error {
	fmt.Fprintln(out, "Waiting for orca-host container to start...")
	deadline := time.Now().Add(pollTimeout)
	for {
		stdout, _, code, err := RunHostShellCommand(
			ctx,
			ssmClient,
			hostID,
			"docker inspect -f '{{.State.Running}}' orca-host 2>/dev/null || true",
			pollInterval,
			30*time.Second,
		)
		if err == nil && code == 0 && strings.TrimSpace(stdout) == "true" {
			return nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("wait for orca-host container on %s: %w", hostID, err)
			}
			return fmt.Errorf("timed out waiting for orca-host container on %s to become ready", hostID)
		}
		if err := sleepWithContext(ctx, pollInterval); err != nil {
			return err
		}
	}
}

func provisionToolchainOnHost(
	ctx context.Context,
	ssmClient SSMAPI,
	out io.Writer,
	hostID string,
	baseImage string,
	m *manifest.Manifest,
	pollInterval time.Duration,
	pollTimeout time.Duration,
) (bool, error) {
	if m == nil {
		return false, nil
	}
	plan := m.ToolchainPlan()
	if len(plan.Steps) == 0 {
		return false, nil
	}

	toolchainFP := m.ToolchainFingerprint()
	persisted, _, _, err := RunHostShellCommand(
		ctx,
		ssmClient,
		hostID,
		fmt.Sprintf("cat %s 2>/dev/null || true", toolchainFingerprintPath),
		pollInterval,
		30*time.Second,
	)
	if err == nil && strings.TrimSpace(persisted) == toolchainFP {
		fmt.Fprintln(out, "Orca Host image is unchanged; skipped toolchain rebuild.")
		return false, nil
	}

	fmt.Fprintln(out, "Building Orca Host Toolchain image on EC2...")
	renderedDockerfile := plan.RenderDockerfile(fmt.Sprintf("FROM %s\n", baseImage))
	b64Dockerfile := base64.StdEncoding.EncodeToString([]byte(renderedDockerfile))
	buildScript := strings.Join([]string{
		"set -euo pipefail",
		fmt.Sprintf("mkdir -p %s", hostStateConfigDir),
		fmt.Sprintf("printf '%%s' %s | base64 -d > %s", posixSingleQuote(b64Dockerfile), toolchainDockerfilePath),
		fmt.Sprintf("docker build -t orca-host:local -f %s %s", toolchainDockerfilePath, hostStateConfigDir),
		fmt.Sprintf("printf 'orca-host:local\\n' > %s", hostImagePointerPath),
		"systemctl restart orca-host.service",
		fmt.Sprintf("printf '%%s' %s > %s", posixSingleQuote(toolchainFP), toolchainFingerprintPath),
	}, " && ")

	_, stderr, code, err := RunHostShellCommand(ctx, ssmClient, hostID, buildScript, pollInterval, pollTimeout)
	if err != nil || code != 0 {
		return false, fmt.Errorf("build Orca Host Toolchain image on EC2 (exit %d): %v (%s)", code, err, strings.TrimSpace(stderr))
	}
	if err := waitForContainerRunning(ctx, ssmClient, out, hostID, pollInterval, pollTimeout); err != nil {
		return false, err
	}
	fmt.Fprintln(out, "Built Orca Host Toolchain image.")
	return true, nil
}

func ensureControllerIAMRole(
	ctx context.Context,
	client IAMAPI,
	region string,
	accountID string,
	instName string,
	functionName string,
	tableName string,
	roleName string,
	hostRoleName string,
) (string, error) {
	trustPolicy := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole"}]}`
	var roleARN string
	getOut, err := client.GetRole(ctx, &iam.GetRoleInput{RoleName: awsString(roleName)})
	if err != nil {
		if !isAPIErrorCode(err, "NoSuchEntity", "NoSuchEntityException") {
			return "", fmt.Errorf("get controller IAM role %s: %w", roleName, err)
		}
		createOut, createErr := client.CreateRole(ctx, &iam.CreateRoleInput{
			RoleName:                 awsString(roleName),
			AssumeRolePolicyDocument: awsString(trustPolicy),
			Description:              awsString("Hosted Orca Lifecycle Controller execution role"),
			Tags: []iamtypes.Tag{
				{Key: awsString(tagKeyInstallation), Value: awsString(instName)},
			},
		})
		if createErr != nil {
			return "", fmt.Errorf("create controller IAM role %s: %w", roleName, createErr)
		}
		if createOut.Role != nil {
			roleARN = awsclient.ToString(createOut.Role.Arn)
		}
	} else if getOut.Role != nil {
		roleARN = awsclient.ToString(getOut.Role.Arn)
	}
	if roleARN == "" {
		roleARN = fmt.Sprintf("arn:aws:iam::%s:role/%s", accountID, roleName)
	}

	policyDoc, err := renderControllerPolicyJSON(region, accountID, instName, functionName, tableName, hostRoleName)
	if err != nil {
		return "", err
	}
	if _, err := client.PutRolePolicy(ctx, &iam.PutRolePolicyInput{
		RoleName:       awsString(roleName),
		PolicyName:     awsString(controllerPolicyName),
		PolicyDocument: awsString(policyDoc),
	}); err != nil {
		return "", fmt.Errorf("put controller IAM inline policy: %w", err)
	}

	return roleARN, nil
}

func renderControllerPolicyJSON(region, accountID, instName, functionName, tableName, hostRoleName string) (string, error) {
	policy := map[string]any{
		"Version": "2012-10-17",
		"Statement": []map[string]any{
			{
				"Effect": "Allow",
				"Action": []string{
					"logs:CreateLogGroup",
					"logs:CreateLogStream",
					"logs:PutLogEvents",
				},
				"Resource": fmt.Sprintf("arn:aws:logs:%s:%s:log-group:/aws/lambda/%s:*", region, accountID, functionName),
			},
			{
				"Effect":   "Allow",
				"Action":   []string{"dynamodb:GetItem", "dynamodb:PutItem"},
				"Resource": fmt.Sprintf("arn:aws:dynamodb:%s:%s:table/%s", region, accountID, tableName),
			},
			{
				"Effect":   "Allow",
				"Action":   []string{"ec2:DescribeInstances", "ec2:DescribeVolumes", "ec2:DescribeSnapshots"},
				"Resource": "*",
			},
			{
				"Effect":   "Allow",
				"Action":   []string{"ec2:StartInstances", "ec2:StopInstances", "ec2:TerminateInstances", "ec2:DeleteVolume", "ec2:CreateSnapshot"},
				"Resource": "*",
				"Condition": map[string]any{
					"StringEquals": map[string]string{
						"aws:ResourceTag/" + tagKeyInstallation: instName,
					},
				},
			},
			{
				"Effect":   "Allow",
				"Action":   []string{"ec2:CreateSnapshot", "ec2:RunInstances"},
				"Resource": fmt.Sprintf("arn:aws:ec2:%s:%s:*/*", region, accountID),
				"Condition": map[string]any{
					"StringEquals": map[string]string{
						"aws:RequestTag/" + tagKeyInstallation: instName,
					},
				},
			},
			{
				"Effect": "Allow",
				"Action": []string{"ec2:RunInstances"},
				"Resource": []string{
					fmt.Sprintf("arn:aws:ec2:%s::image/*", region),
					fmt.Sprintf("arn:aws:ec2:%s::snapshot/*", region),
					fmt.Sprintf("arn:aws:ec2:%s:%s:subnet/*", region, accountID),
					fmt.Sprintf("arn:aws:ec2:%s:%s:network-interface/*", region, accountID),
					fmt.Sprintf("arn:aws:ec2:%s:%s:security-group/*", region, accountID),
					fmt.Sprintf("arn:aws:ec2:%s:%s:launch-template/*", region, accountID),
					fmt.Sprintf("arn:aws:ec2:%s:%s:key-pair/*", region, accountID),
				},
			},
			{
				"Effect":   "Allow",
				"Action":   []string{"ec2:CreateTags"},
				"Resource": fmt.Sprintf("arn:aws:ec2:%s:%s:*/*", region, accountID),
			},
			{
				"Effect":   "Allow",
				"Action":   []string{"iam:PassRole"},
				"Resource": fmt.Sprintf("arn:aws:iam::%s:role/%s", accountID, hostRoleName),
			},
			{
				"Effect": "Allow",
				"Action": []string{"ssm:SendCommand"},
				"Resource": []string{
					fmt.Sprintf("arn:aws:ssm:%s::document/AWS-RunShellScript", region),
					fmt.Sprintf("arn:aws:ec2:%s:%s:instance/*", region, accountID),
				},
			},
			{
				"Effect":   "Allow",
				"Action":   []string{"ssm:GetCommandInvocation"},
				"Resource": "*",
			},
		},
	}
	raw, err := json.Marshal(policy)
	if err != nil {
		return "", fmt.Errorf("encode controller IAM policy: %w", err)
	}
	return string(raw), nil
}

func ensureLambdaController(
	ctx context.Context,
	client LambdaAPI,
	out io.Writer,
	instName string,
	functionName string,
	roleARN string,
	zipBytes []byte,
	envVars map[string]string,
	pollInterval time.Duration,
	pollTimeout time.Duration,
	retryInterval time.Duration,
) (string, error) {
	_, err := client.GetFunction(ctx, &lambda.GetFunctionInput{
		FunctionName: awsString(functionName),
	})
	if err != nil {
		if !isAPIErrorCode(err, "ResourceNotFoundException") {
			return "", fmt.Errorf("get Lambda function %s: %w", functionName, err)
		}
		fmt.Fprintf(out, "Deploying Lifecycle Controller Lambda %s...\n", functionName)
		if err := retryOnTransientIAM(ctx, retryInterval, 8, func() error {
			_, createErr := client.CreateFunction(ctx, &lambda.CreateFunctionInput{
				FunctionName:  awsString(functionName),
				Runtime:       lambdatypes.RuntimeProvidedal2023,
				Architectures: []lambdatypes.Architecture{lambdatypes.ArchitectureArm64},
				Handler:       awsString("bootstrap"),
				Role:          awsString(roleARN),
				MemorySize:    awsclient.Int32(256),
				Timeout:       awsclient.Int32(300),
				Code: &lambdatypes.FunctionCode{
					ZipFile: zipBytes,
				},
				Environment: &lambdatypes.Environment{
					Variables: envVars,
				},
				Tags: map[string]string{
					tagKeyInstallation: instName,
				},
			})
			return createErr
		}); err != nil {
			return "", fmt.Errorf("create Lambda function %s: %w", functionName, err)
		}
		if err := waitForLambdaReady(ctx, client, functionName, pollInterval, pollTimeout); err != nil {
			return "", err
		}
	} else {
		fmt.Fprintf(out, "Updating Lifecycle Controller Lambda %s...\n", functionName)
		if _, err := client.UpdateFunctionCode(ctx, &lambda.UpdateFunctionCodeInput{
			FunctionName: awsString(functionName),
			ZipFile:      zipBytes,
		}); err != nil {
			return "", fmt.Errorf("update Lambda code %s: %w", functionName, err)
		}
		if err := waitForLambdaReady(ctx, client, functionName, pollInterval, pollTimeout); err != nil {
			return "", err
		}

		if _, err := client.UpdateFunctionConfiguration(ctx, &lambda.UpdateFunctionConfigurationInput{
			FunctionName: awsString(functionName),
			Role:         awsString(roleARN),
			Runtime:      lambdatypes.RuntimeProvidedal2023,
			Handler:      awsString("bootstrap"),
			MemorySize:   awsclient.Int32(256),
			Timeout:      awsclient.Int32(300),
			Environment: &lambdatypes.Environment{
				Variables: envVars,
			},
		}); err != nil {
			return "", fmt.Errorf("update Lambda configuration %s: %w", functionName, err)
		}
		if err := waitForLambdaReady(ctx, client, functionName, pollInterval, pollTimeout); err != nil {
			return "", err
		}
	}

	var functionURL string
	urlOut, err := client.GetFunctionUrlConfig(ctx, &lambda.GetFunctionUrlConfigInput{
		FunctionName: awsString(functionName),
	})
	if err != nil {
		if !isAPIErrorCode(err, "ResourceNotFoundException") {
			return "", fmt.Errorf("get Lambda Function URL %s: %w", functionName, err)
		}
		createURLOut, createErr := client.CreateFunctionUrlConfig(ctx, &lambda.CreateFunctionUrlConfigInput{
			FunctionName: awsString(functionName),
			AuthType:     lambdatypes.FunctionUrlAuthTypeNone,
		})
		if createErr != nil {
			return "", fmt.Errorf("create Lambda Function URL %s: %w", functionName, createErr)
		}
		functionURL = awsclient.ToString(createURLOut.FunctionUrl)
	} else {
		functionURL = awsclient.ToString(urlOut.FunctionUrl)
	}

	for _, perm := range []*lambda.AddPermissionInput{
		{
			FunctionName:        awsString(functionName),
			StatementId:         awsString("FunctionURLPublicInvokeUrl"),
			Action:              awsString("lambda:InvokeFunctionUrl"),
			Principal:           awsString("*"),
			FunctionUrlAuthType: lambdatypes.FunctionUrlAuthTypeNone,
		},
		{
			FunctionName:          awsString(functionName),
			StatementId:           awsString("FunctionURLPublicInvoke"),
			Action:                awsString("lambda:InvokeFunction"),
			Principal:             awsString("*"),
			InvokedViaFunctionUrl: awsclient.Bool(true),
		},
	} {
		if _, err := client.AddPermission(ctx, perm); err != nil && !isAPIErrorCode(err, "ResourceConflictException") {
			return "", fmt.Errorf("add Lambda Function URL permission (%s): %w", awsclient.ToString(perm.StatementId), err)
		}
	}

	trimmedURL := strings.TrimRight(strings.TrimSpace(functionURL), "/")
	if trimmedURL == "" {
		return "", fmt.Errorf("Lambda Function URL for %s is empty", functionName)
	}
	return trimmedURL, nil
}

func waitForLambdaReady(
	ctx context.Context,
	client LambdaAPI,
	functionName string,
	pollInterval time.Duration,
	pollTimeout time.Duration,
) error {
	deadline := time.Now().Add(pollTimeout)
	for {
		cfg, err := client.GetFunctionConfiguration(ctx, &lambda.GetFunctionConfigurationInput{
			FunctionName: awsString(functionName),
		})
		if err == nil {
			if cfg.State == lambdatypes.StateFailed {
				return fmt.Errorf("Lambda function %s entered Failed state (%s)", functionName, awsclient.ToString(cfg.StateReason))
			}
			if cfg.LastUpdateStatus == lambdatypes.LastUpdateStatusFailed {
				return fmt.Errorf("Lambda function %s update failed (%s)", functionName, awsclient.ToString(cfg.LastUpdateStatusReason))
			}
			if (cfg.State == "" || cfg.State == lambdatypes.StateActive) &&
				(cfg.LastUpdateStatus == "" || cfg.LastUpdateStatus == lambdatypes.LastUpdateStatusSuccessful) {
				return nil
			}
		} else if !isAPIErrorCode(err, "ResourceConflictException") {
			return fmt.Errorf("get Lambda configuration %s: %w", functionName, err)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for Lambda function %s to become ready", functionName)
		}
		if err := sleepWithContext(ctx, pollInterval); err != nil {
			return err
		}
	}
}

func bootstrapAWSHost(
	ctx context.Context,
	ssmClient SSMAPI,
	out io.Writer,
	hostID string,
	secrets map[string]string,
	hostRebuilt bool,
	pollInterval time.Duration,
	pollTimeout time.Duration,
) (string, error) {
	secretsWritten, err := persistAWSHostSecrets(ctx, ssmClient, out, hostID, secrets, pollInterval, pollTimeout)
	if err != nil {
		return "", err
	}
	if secretsWritten && !hostRebuilt {
		fmt.Fprintln(out, "Restarting Orca Host service so orca-ide inherits updated secrets...")
		_, stderr, code, restartErr := RunHostShellCommand(ctx, ssmClient, hostID, "systemctl restart orca-host.service", pollInterval, 30*time.Second)
		if restartErr != nil || code != 0 {
			return "", fmt.Errorf("restart orca-host.service (exit %d): %v (%s)", code, restartErr, strings.TrimSpace(stderr))
		}
		if err := waitForContainerRunning(ctx, ssmClient, out, hostID, pollInterval, pollTimeout); err != nil {
			return "", err
		}
	}

	if err := ensureAWSRelayAuth(ctx, ssmClient, out, hostID, pollInterval, pollTimeout); err != nil {
		return "", err
	}
	return createAWSOrcaPairingOffer(ctx, ssmClient, out, hostID, pollInterval, pollTimeout)
}

func persistAWSHostSecrets(
	ctx context.Context,
	ssmClient SSMAPI,
	out io.Writer,
	hostID string,
	secrets map[string]string,
	pollInterval time.Duration,
	pollTimeout time.Duration,
) (bool, error) {
	keys := make([]string, 0, len(secrets))
	for k, v := range secrets {
		if strings.TrimSpace(v) != "" {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		fmt.Fprintln(out, "Skipped GitHub PAT setup.")
		return false, nil
	}
	sort.Strings(keys)

	var envBuf strings.Builder
	for _, k := range keys {
		envBuf.WriteString(fmt.Sprintf("export %s=%s\n", k, posixSingleQuote(secrets[k])))
	}
	b64Env := base64.StdEncoding.EncodeToString([]byte(envBuf.String()))

	steps := []string{
		fmt.Sprintf("mkdir -p %s", hostStateConfigDir),
		"umask 077",
		fmt.Sprintf("printf '%%s' %s | base64 -d > %s/env", posixSingleQuote(b64Env), hostStateConfigDir),
		fmt.Sprintf("chmod 600 %s/env", hostStateConfigDir),
		`for rc in /data/home/.profile /data/home/.bashrc; do grep -qsF '/data/home/.config/orca-host/env' "$rc" || printf '\n[ -f /data/home/.config/orca-host/env ] && . /data/home/.config/orca-host/env\n' >> "$rc"; done`,
		fmt.Sprintf(". %s/env", hostStateConfigDir),
	}
	hasGHToken := strings.TrimSpace(secrets["GH_TOKEN"]) != ""
	if hasGHToken {
		steps = append(steps, "gh auth setup-git")
	}

	_, stderr, code, err := RunContainerCommand(ctx, ssmClient, hostID, strings.Join(steps, " && "), pollInterval, pollTimeout)
	if err != nil || code != 0 {
		return false, fmt.Errorf("persist secrets in Host State (exit %d): %v (%s)", code, err, strings.TrimSpace(stderr))
	}
	if hasGHToken {
		fmt.Fprintln(out, "Saved secrets in Host State and ran gh auth setup-git.")
	} else {
		fmt.Fprintln(out, "Saved secrets in Host State.")
	}
	return true, nil
}

func ensureAWSRelayAuth(
	ctx context.Context,
	ssmClient SSMAPI,
	out io.Writer,
	hostID string,
	pollInterval time.Duration,
	pollTimeout time.Duration,
) error {
	_, _, code, err := RunContainerCommand(ctx, ssmClient, hostID, "orca-ide auth status --json", pollInterval, 30*time.Second)
	if err == nil && code == 0 {
		fmt.Fprintln(out, "Orca Relay is already signed in on the Orca Host.")
		return nil
	}

	fmt.Fprintln(out, "Sign in to Orca Relay on the Orca Host.")
	fmt.Fprintln(out, "Open the verification URL in a browser, confirm the code, and approve.")

	startCmd := "rm -f /tmp/orca-auth.log && (orca-ide auth login </dev/null >/tmp/orca-auth.log 2>&1 &)"
	if _, stderr, startCode, startErr := RunContainerCommand(ctx, ssmClient, hostID, startCmd, pollInterval, 30*time.Second); startErr != nil || startCode != 0 {
		return fmt.Errorf("start orca-ide auth login (exit %d): %v (%s)", startCode, startErr, strings.TrimSpace(stderr))
	}
	defer func() {
		_, _, _, _ = RunContainerCommand(ctx, ssmClient, hostID, "rm -f /tmp/orca-auth.log", pollInterval, 15*time.Second)
	}()

	printedPrompt := false
	deadline := time.Now().Add(pollTimeout)
	for {
		if !printedPrompt {
			logOut, _, _, _ := RunContainerCommand(ctx, ssmClient, hostID, "cat /tmp/orca-auth.log 2>/dev/null || true", pollInterval, 15*time.Second)
			if trimmed := strings.TrimSpace(logOut); trimmed != "" {
				fmt.Fprintln(out, trimmed)
				printedPrompt = true
			}
		}

		_, _, statusCode, statusErr := RunContainerCommand(ctx, ssmClient, hostID, "orca-ide auth status --json", pollInterval, 20*time.Second)
		if statusErr == nil && statusCode == 0 {
			fmt.Fprintln(out, "Orca Relay sign-in complete.")
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("timed out waiting for Orca Relay sign-in")
		}
		if err := sleepWithContext(ctx, pollInterval); err != nil {
			return err
		}
	}
}

func createAWSOrcaPairingOffer(
	ctx context.Context,
	ssmClient SSMAPI,
	out io.Writer,
	hostID string,
	pollInterval time.Duration,
	pollTimeout time.Duration,
) (string, error) {
	var stdout, stderr string
	var code int32
	var err error
	for attempt := 0; attempt < 15; attempt++ {
		stdout, stderr, code, err = RunContainerCommand(ctx, ssmClient, hostID, "orca-ide pair --mobile --relay --json", pollInterval, 30*time.Second)
		if err == nil && code == 0 {
			break
		}
		if attempt == 14 {
			return "", fmt.Errorf("create initial Orca Pairing offer (exit %d): %v (%s)", code, err, strings.TrimSpace(stderr))
		}
		if sleepErr := sleepWithContext(ctx, pollInterval); sleepErr != nil {
			return "", sleepErr
		}
	}

	pairingURL := extractOrcaPairingURL(stdout)
	fmt.Fprintln(out, "")
	fmt.Fprintln(out, "=== Orca Pairing (Mobile via Relay) ===")
	if pairingURL != "" {
		if qr, qrErr := pairing.RenderTerminalQR(pairingURL); qrErr == nil {
			fmt.Fprintln(out, "Scan this QR code in Orca Mobile (expires in 10 minutes):")
			fmt.Fprint(out, qr)
		}
		fmt.Fprintf(out, "Orca Pairing URL: %s\n", pairingURL)
	} else {
		fmt.Fprintln(out, strings.TrimSpace(stdout))
	}
	fmt.Fprintln(out, "")
	return pairingURL, nil
}

func applyConfigurationOnHost(
	ctx context.Context,
	ssmClient SSMAPI,
	out io.Writer,
	hostID string,
	m *manifest.Manifest,
	pollInterval time.Duration,
	pollTimeout time.Duration,
) error {
	script := m.ConfigurationPlan().RenderScript()
	if script == "" {
		return nil
	}
	fmt.Fprintln(out, "Applying Configuration to Host State...")
	_, stderr, code, err := RunContainerCommand(ctx, ssmClient, hostID, script, pollInterval, pollTimeout)
	if err != nil || code != 0 {
		return fmt.Errorf("apply Configuration to Host State (exit %d): %v (%s)", code, err, strings.TrimSpace(stderr))
	}
	return nil
}

func printControllerPairing(out io.Writer, controllerURL, code, payload string) error {
	qr, err := pairing.RenderTerminalQR(payload)
	if err != nil {
		return err
	}
	deepLink, err := pairing.FormatDeepLink(controllerURL, code)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "")
	fmt.Fprintln(out, "=== Controller Pairing ===")
	fmt.Fprintln(out, "Scan this QR code in the Lifecycle App, or open the pairing link on your phone:")
	fmt.Fprint(out, qr)
	fmt.Fprintf(out, "Pairing Link: %s\n", deepLink)
	fmt.Fprintf(out, "Manual URL:   %s\n", controllerURL)
	fmt.Fprintf(out, "Manual Code:  %s\n", code)
	fmt.Fprintf(out, "QR Payload:   %s\n", payload)
	fmt.Fprintln(out, "")
	return nil
}

func installationTags(installationName, name, role string) []ec2types.Tag {
	var tags []ec2types.Tag
	if name != "" {
		tags = append(tags, ec2types.Tag{Key: awsString("Name"), Value: awsString(name)})
	}
	if installationName != "" {
		tags = append(tags, ec2types.Tag{Key: awsString(tagKeyInstallation), Value: awsString(installationName)})
	}
	if role != "" {
		tags = append(tags, ec2types.Tag{Key: awsString(tagKeyRole), Value: awsString(role)})
	}
	return tags
}

func cloneStringMap(src map[string]string) map[string]string {
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func extractOrcaPairingURL(rawJSON string) string {
	trimmed := strings.TrimSpace(rawJSON)
	if trimmed == "" {
		return ""
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		start := strings.IndexByte(trimmed, '{')
		end := strings.LastIndexByte(trimmed, '}')
		if start >= 0 && end > start {
			_ = json.Unmarshal([]byte(trimmed[start:end+1]), &parsed)
		}
	}
	if parsed != nil {
		if found := findOrcaPairingURL(parsed); found != "" {
			return found
		}
	}
	for _, field := range strings.Fields(trimmed) {
		cleaned := strings.Trim(field, `"'(),[]{}<>`)
		if strings.HasPrefix(cleaned, "orca://") {
			return cleaned
		}
	}
	return ""
}

func findOrcaPairingURL(m map[string]any) string {
	for _, key := range []string{"pairingUrl", "pairing_url", "url", "deepLink", "link"} {
		if val, ok := m[key].(string); ok && strings.TrimSpace(val) != "" {
			return strings.TrimSpace(val)
		}
	}
	for _, nestedKey := range []string{"result", "data"} {
		if nested, ok := m[nestedKey].(map[string]any); ok {
			if found := findOrcaPairingURL(nested); found != "" {
				return found
			}
		}
	}
	return ""
}

func posixSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
