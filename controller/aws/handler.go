package aws

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/hosted-orca/controller/server"
)

// NewControllerHandler builds the HTTP handler for an AWS-hosted Lifecycle Controller.
func NewControllerHandler(ctx context.Context, getenv func(string) string) (http.Handler, error) {
	tableName := strings.TrimSpace(getenv("AWS_DYNAMODB_TABLE"))
	if tableName == "" {
		return nil, errors.New("AWS_DYNAMODB_TABLE is required")
	}

	region := strings.TrimSpace(getenv("AWS_REGION"))
	if region == "" {
		region = strings.TrimSpace(getenv("AWS_DEFAULT_REGION"))
	}

	var loadOpts []func(*awsconfig.LoadOptions) error
	if region != "" {
		loadOpts = append(loadOpts, awsconfig.WithRegion(region))
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, loadOpts...)
	if err != nil {
		return nil, fmt.Errorf("load aws config: %w", err)
	}
	if region == "" {
		region = awsCfg.Region
	}

	st := NewDynamoStore(dynamodb.NewFromConfig(awsCfg), tableName)
	if err := st.SeedHostMetadata(strings.TrimSpace(getenv("ORCA_HOST_ID")), strings.TrimSpace(getenv("ORCA_VOLUME_ID"))); err != nil {
		return nil, err
	}
	if secretHash := strings.TrimSpace(getenv("CONTROLLER_PAIRING_SECRET_HASH")); secretHash != "" {
		if err := st.SeedPairingSecretHash(secretHash); err != nil {
			return nil, err
		}
	} else if secret := strings.TrimSpace(getenv("CONTROLLER_PAIRING_SECRET")); secret != "" {
		if err := st.SeedPairingSecret(secret); err != nil {
			return nil, err
		}
	}

	volumeSizeGB := 0
	if rawSize := strings.TrimSpace(getenv("ORCA_VOLUME_SIZE_GB")); rawSize != "" {
		if parsed, err := strconv.Atoi(rawSize); err == nil && parsed > 0 {
			volumeSizeGB = parsed
		}
	}

	installationName := strings.TrimSpace(getenv("ORCA_INSTALLATION_NAME"))
	provider := NewProvider(Config{
		EC2:              ec2.NewFromConfig(awsCfg),
		InstallationName: installationName,
		Region:           region,
		LaunchTemplateID: strings.TrimSpace(getenv("AWS_LAUNCH_TEMPLATE_ID")),
		VolumeSizeGB:     volumeSizeGB,
	})
	helper := NewSSMHelper(ssm.NewFromConfig(awsCfg))

	return server.NewHandler(server.Config{
		HostID:     strings.TrimSpace(getenv("ORCA_HOST_ID")),
		VolumeID:   strings.TrimSpace(getenv("ORCA_VOLUME_ID")),
		HostApp:    installationName,
		Region:     region,
		Provider:   provider,
		HostHelper: helper,
		Store:      st,
	}), nil
}
