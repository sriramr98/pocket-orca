package aws_test

import (
	"context"
	"strings"
	"testing"
	"time"

	awsclient "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	awsprovider "github.com/hosted-orca/controller/aws"
)

type fakeSSM struct {
	sendFn func(ctx context.Context, in *ssm.SendCommandInput) (*ssm.SendCommandOutput, error)
	getFn  func(ctx context.Context, in *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error)
}

func (f *fakeSSM) SendCommand(ctx context.Context, in *ssm.SendCommandInput, _ ...func(*ssm.Options)) (*ssm.SendCommandOutput, error) {
	return f.sendFn(ctx, in)
}

func (f *fakeSSM) GetCommandInvocation(ctx context.Context, in *ssm.GetCommandInvocationInput, _ ...func(*ssm.Options)) (*ssm.GetCommandInvocationOutput, error) {
	return f.getFn(ctx, in)
}

func TestSSMHelperRelayStatusAndRetriesInvocationDoesNotExist(t *testing.T) {
	t.Parallel()

	attempts := 0
	var sentCmd string
	helper := awsprovider.NewSSMHelperWithConfig(awsprovider.SSMHelperConfig{
		PollInterval: time.Millisecond,
		PollTimeout:  time.Second,
		Client: &fakeSSM{
			sendFn: func(_ context.Context, in *ssm.SendCommandInput) (*ssm.SendCommandOutput, error) {
				sentCmd = in.Parameters["commands"][0]
				return &ssm.SendCommandOutput{
					Command: &ssmtypes.Command{CommandId: awsclient.String("cmd-1")},
				}, nil
			},
			getFn: func(_ context.Context, _ *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
				attempts++
				if attempts == 1 {
					return nil, fakeAPIError{code: "InvocationDoesNotExist", message: "not ready"}
				}
				if attempts == 2 {
					return &ssm.GetCommandInvocationOutput{Status: ssmtypes.CommandInvocationStatusInProgress}, nil
				}
				return &ssm.GetCommandInvocationOutput{
					Status:                ssmtypes.CommandInvocationStatusSuccess,
					ResponseCode:          0,
					StandardOutputContent: awsclient.String(`{"signedIn":true}`),
				}, nil
			},
		},
	})

	status, err := helper.RelayStatus(context.Background(), "i-123")
	if err != nil {
		t.Fatalf("RelayStatus failed: %v", err)
	}
	if !status.SignedIn {
		t.Fatal("expected SignedIn=true")
	}
	if !strings.Contains(sentCmd, "docker exec orca-host") || !strings.Contains(sentCmd, "orca-ide auth status --json") {
		t.Fatalf("unexpected SSM command: %s", sentCmd)
	}

	// Exit code 1 without docker daemon error -> SignedIn=false.
	helperUnsigned := awsprovider.NewSSMHelperWithConfig(awsprovider.SSMHelperConfig{
		PollInterval: time.Millisecond,
		PollTimeout:  time.Second,
		Client: &fakeSSM{
			sendFn: func(_ context.Context, _ *ssm.SendCommandInput) (*ssm.SendCommandOutput, error) {
				return &ssm.SendCommandOutput{Command: &ssmtypes.Command{CommandId: awsclient.String("cmd-2")}}, nil
			},
			getFn: func(_ context.Context, _ *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
				return &ssm.GetCommandInvocationOutput{
					Status:               ssmtypes.CommandInvocationStatusFailed,
					ResponseCode:         1,
					StandardErrorContent: awsclient.String("not signed in"),
				}, nil
			},
		},
	})
	unsignedStatus, err := helperUnsigned.RelayStatus(context.Background(), "i-123")
	if err != nil || unsignedStatus.SignedIn {
		t.Fatalf("expected SignedIn=false with nil error, got %+v err=%v", unsignedStatus, err)
	}

	// Docker container error with exit 125 or daemon error -> error.
	helperDockerErr := awsprovider.NewSSMHelperWithConfig(awsprovider.SSMHelperConfig{
		PollInterval: time.Millisecond,
		PollTimeout:  time.Second,
		Client: &fakeSSM{
			sendFn: func(_ context.Context, _ *ssm.SendCommandInput) (*ssm.SendCommandOutput, error) {
				return &ssm.SendCommandOutput{Command: &ssmtypes.Command{CommandId: awsclient.String("cmd-3")}}, nil
			},
			getFn: func(_ context.Context, _ *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
				return &ssm.GetCommandInvocationOutput{
					Status:               ssmtypes.CommandInvocationStatusFailed,
					ResponseCode:         125,
					StandardErrorContent: awsclient.String("Error response from daemon: No such container: orca-host"),
				}, nil
			},
		},
	})
	if _, err := helperDockerErr.RelayStatus(context.Background(), "i-123"); err == nil {
		t.Fatal("expected error when docker container is missing")
	}
}

func TestSSMHelperCreateMobilePairing(t *testing.T) {
	t.Parallel()

	helper := awsprovider.NewSSMHelperWithConfig(awsprovider.SSMHelperConfig{
		PollInterval: time.Millisecond,
		PollTimeout:  time.Second,
		Client: &fakeSSM{
			sendFn: func(_ context.Context, _ *ssm.SendCommandInput) (*ssm.SendCommandOutput, error) {
				return &ssm.SendCommandOutput{Command: &ssmtypes.Command{CommandId: awsclient.String("cmd-pair")}}, nil
			},
			getFn: func(_ context.Context, _ *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
				return &ssm.GetCommandInvocationOutput{
					Status:                ssmtypes.CommandInvocationStatusSuccess,
					StandardOutputContent: awsclient.String(`{"result":{"pairingUrl":"orca://pair?code=aws-mobile-1"}}`),
				}, nil
			},
		},
	})

	offer, err := helper.CreateMobilePairing(context.Background(), "i-123")
	if err != nil {
		t.Fatalf("CreateMobilePairing failed: %v", err)
	}
	if offer.PairingURL != "orca://pair?code=aws-mobile-1" {
		t.Fatalf("unexpected pairing URL: %q", offer.PairingURL)
	}
}
