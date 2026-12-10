package aws_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"
	awsclient "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	awsprovider "github.com/hosted-orca/controller/aws"
	"github.com/hosted-orca/controller/server"
)

func TestLambdaHandlerEndToEndWithAWSProviderStoreAndSSM(t *testing.T) {
	t.Parallel()

	ddb := &fakeDynamoDB{}
	st := awsprovider.NewDynamoStore(ddb, "orca-aws1-controller-state")
	if err := st.SeedHostMetadata("i-aws1", "vol-aws1"); err != nil {
		t.Fatalf("SeedHostMetadata: %v", err)
	}
	if err := st.SeedPairingSecret("pair-secret-aws"); err != nil {
		t.Fatalf("SeedPairingSecret: %v", err)
	}

	instanceState := ec2types.InstanceStateNameStopped
	provider := awsprovider.NewProvider(awsprovider.Config{
		InstallationName: "orca-aws1",
		Region:           "ap-south-1",
		LaunchTemplateID: "lt-aws1",
		EC2: &fakeEC2{
			describeInstancesFn: func(_ context.Context, _ *ec2.DescribeInstancesInput) (*ec2.DescribeInstancesOutput, error) {
				return &ec2.DescribeInstancesOutput{
					Reservations: []ec2types.Reservation{{
						Instances: []ec2types.Instance{{
							InstanceId: awsclient.String("i-aws1"),
							State:      &ec2types.InstanceState{Name: instanceState},
						}},
					}},
				}, nil
			},
			startInstancesFn: func(_ context.Context, _ *ec2.StartInstancesInput) (*ec2.StartInstancesOutput, error) {
				instanceState = ec2types.InstanceStateNameRunning
				return &ec2.StartInstancesOutput{}, nil
			},
			stopInstancesFn: func(_ context.Context, _ *ec2.StopInstancesInput) (*ec2.StopInstancesOutput, error) {
				instanceState = ec2types.InstanceStateNameStopped
				return &ec2.StopInstancesOutput{}, nil
			},
		},
	})

	helper := awsprovider.NewSSMHelperWithConfig(awsprovider.SSMHelperConfig{
		PollInterval: time.Millisecond,
		PollTimeout:  time.Second,
		Client: &fakeSSM{
			sendFn: func(_ context.Context, in *ssm.SendCommandInput) (*ssm.SendCommandOutput, error) {
				cmd := in.Parameters["commands"][0]
				return &ssm.SendCommandOutput{
					Command: &ssmtypes.Command{CommandId: awsclient.String(cmd)},
				}, nil
			},
			getFn: func(_ context.Context, in *ssm.GetCommandInvocationInput) (*ssm.GetCommandInvocationOutput, error) {
				cmdID := awsclient.ToString(in.CommandId)
				if cmdID == "" {
					return nil, nil
				}
				if len(cmdID) > 0 && (cmdID[0] == 'd') && (stringContains(cmdID, "auth status")) {
					return &ssm.GetCommandInvocationOutput{
						Status:                ssmtypes.CommandInvocationStatusSuccess,
						StandardOutputContent: awsclient.String(`{"signedIn":true}`),
					}, nil
				}
				return &ssm.GetCommandInvocationOutput{
					Status:                ssmtypes.CommandInvocationStatusSuccess,
					StandardOutputContent: awsclient.String(`{"pairingUrl":"orca://pair?code=lambda-ssm"}`),
				}, nil
			},
		},
	})

	lambdaFn := awsprovider.NewLambdaHandler(server.NewHandler(server.Config{
		HostID:     "i-aws1",
		VolumeID:   "vol-aws1",
		HostApp:    "orca-aws1",
		Region:     "ap-south-1",
		Provider:   provider,
		HostHelper: helper,
		Store:      st,
	}))

	// Unauthenticated /status -> 401.
	unauthResp, err := lambdaFn(context.Background(), events.LambdaFunctionURLRequest{
		RawPath: "/status",
		RequestContext: events.LambdaFunctionURLRequestContext{
			HTTP: events.LambdaFunctionURLRequestContextHTTPDescription{Method: http.MethodGet},
		},
	})
	if err != nil {
		t.Fatalf("lambda unauth status: %v", err)
	}
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", unauthResp.StatusCode)
	}

	// Base64-encoded POST /pair.
	encodedPair := base64.StdEncoding.EncodeToString([]byte(`{"code":"pair-secret-aws"}`))
	pairResp, err := lambdaFn(context.Background(), events.LambdaFunctionURLRequest{
		RawPath:         "/pair",
		Body:            encodedPair,
		IsBase64Encoded: true,
		Headers:         map[string]string{"content-type": "application/json"},
		RequestContext: events.LambdaFunctionURLRequestContext{
			HTTP: events.LambdaFunctionURLRequestContextHTTPDescription{Method: http.MethodPost},
		},
	})
	if err != nil {
		t.Fatalf("lambda pair: %v", err)
	}
	if pairResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /pair, got %d (%s)", pairResp.StatusCode, pairResp.Body)
	}
	var pairBody struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(pairResp.Body), &pairBody); err != nil || pairBody.Token == "" {
		t.Fatalf("unexpected pair body %q: %v", pairResp.Body, err)
	}

	authHeader := map[string]string{"authorization": "Bearer " + pairBody.Token}

	// POST /wake.
	wakeResp, err := lambdaFn(context.Background(), events.LambdaFunctionURLRequest{
		RawPath: "/wake",
		Headers: authHeader,
		RequestContext: events.LambdaFunctionURLRequestContext{
			HTTP: events.LambdaFunctionURLRequestContextHTTPDescription{Method: http.MethodPost},
		},
	})
	if err != nil || wakeResp.StatusCode != http.StatusOK {
		t.Fatalf("lambda /wake failed: status=%d err=%v body=%s", wakeResp.StatusCode, err, wakeResp.Body)
	}

	// GET /status -> started.
	statusResp, err := lambdaFn(context.Background(), events.LambdaFunctionURLRequest{
		RawPath: "/status",
		Headers: authHeader,
		RequestContext: events.LambdaFunctionURLRequestContext{
			HTTP: events.LambdaFunctionURLRequestContextHTTPDescription{Method: http.MethodGet},
		},
	})
	if err != nil || statusResp.StatusCode != http.StatusOK {
		t.Fatalf("lambda /status failed: status=%d err=%v", statusResp.StatusCode, err)
	}
	if !stringContains(statusResp.Body, `"status":"started"`) {
		t.Fatalf("expected started status, got %s", statusResp.Body)
	}

	// GET /host/relay -> signed_in true.
	relayResp, err := lambdaFn(context.Background(), events.LambdaFunctionURLRequest{
		RawPath: "/host/relay",
		Headers: authHeader,
		RequestContext: events.LambdaFunctionURLRequestContext{
			HTTP: events.LambdaFunctionURLRequestContextHTTPDescription{Method: http.MethodGet},
		},
	})
	if err != nil || relayResp.StatusCode != http.StatusOK || !stringContains(relayResp.Body, `"signed_in":true`) {
		t.Fatalf("lambda /host/relay failed: status=%d body=%s err=%v", relayResp.StatusCode, relayResp.Body, err)
	}

	// POST /host/pair -> pairing_url.
	hostPairResp, err := lambdaFn(context.Background(), events.LambdaFunctionURLRequest{
		RawPath: "/host/pair",
		Headers: authHeader,
		RequestContext: events.LambdaFunctionURLRequestContext{
			HTTP: events.LambdaFunctionURLRequestContextHTTPDescription{Method: http.MethodPost},
		},
	})
	if err != nil || hostPairResp.StatusCode != http.StatusOK || !stringContains(hostPairResp.Body, `"pairing_url":"orca://pair?code=lambda-ssm"`) {
		t.Fatalf("lambda /host/pair failed: status=%d body=%s err=%v", hostPairResp.StatusCode, hostPairResp.Body, err)
	}

	// POST /stop.
	stopResp, err := lambdaFn(context.Background(), events.LambdaFunctionURLRequest{
		RawPath: "/stop",
		Headers: authHeader,
		RequestContext: events.LambdaFunctionURLRequestContext{
			HTTP: events.LambdaFunctionURLRequestContextHTTPDescription{Method: http.MethodPost},
		},
	})
	if err != nil || stopResp.StatusCode != http.StatusOK {
		t.Fatalf("lambda /stop failed: status=%d body=%s err=%v", stopResp.StatusCode, stopResp.Body, err)
	}
}

func stringContains(haystack, needle string) bool {
	return len(needle) == 0 || (len(haystack) >= len(needle) && indexOf(haystack, needle) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
