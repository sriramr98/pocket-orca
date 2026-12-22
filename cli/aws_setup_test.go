package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	awsclient "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/hosted-orca/cli/awsinstaller"
	"github.com/hosted-orca/cli/userconfig"
)

type setupFakeIAM struct {
	*cliFakeIAM
	deniedAction string
	createdUsers []string
	createdKeys  []string
	policies     map[string]string
}

func newSetupFakeIAM() *setupFakeIAM {
	return &setupFakeIAM{
		cliFakeIAM: &cliFakeIAM{roles: map[string]string{}, profiles: map[string][]string{}},
		policies:   map[string]string{},
	}
}

func (f *setupFakeIAM) SimulatePrincipalPolicy(_ context.Context, in *iam.SimulatePrincipalPolicyInput, _ ...func(*iam.Options)) (*iam.SimulatePrincipalPolicyOutput, error) {
	var results []iamtypes.EvaluationResult
	for _, action := range in.ActionNames {
		a := action
		decision := iamtypes.PolicyEvaluationDecisionTypeAllowed
		if f.deniedAction != "" && a == f.deniedAction {
			decision = iamtypes.PolicyEvaluationDecisionTypeImplicitDeny
		}
		results = append(results, iamtypes.EvaluationResult{
			EvalActionName: &a,
			EvalDecision:   decision,
		})
	}
	return &iam.SimulatePrincipalPolicyOutput{EvaluationResults: results}, nil
}

func (f *setupFakeIAM) CreateUser(ctx context.Context, in *iam.CreateUserInput, optFns ...func(*iam.Options)) (*iam.CreateUserOutput, error) {
	f.createdUsers = append(f.createdUsers, awsclient.ToString(in.UserName))
	return f.cliFakeIAM.CreateUser(ctx, in, optFns...)
}

func (f *setupFakeIAM) CreatePolicy(ctx context.Context, in *iam.CreatePolicyInput, optFns ...func(*iam.Options)) (*iam.CreatePolicyOutput, error) {
	f.policies[awsclient.ToString(in.PolicyName)] = awsclient.ToString(in.PolicyDocument)
	return f.cliFakeIAM.CreatePolicy(ctx, in, optFns...)
}

func (f *setupFakeIAM) CreateAccessKey(ctx context.Context, in *iam.CreateAccessKeyInput, optFns ...func(*iam.Options)) (*iam.CreateAccessKeyOutput, error) {
	out, err := f.cliFakeIAM.CreateAccessKey(ctx, in, optFns...)
	if err == nil && out.AccessKey != nil {
		f.createdKeys = append(f.createdKeys, awsclient.ToString(out.AccessKey.AccessKeyId))
	}
	return out, err
}

func newTestAWSClients(iamClient awsinstaller.IAMAPI) (awsinstaller.Clients, *cliFakeDynamo, *cliFakeEC2) {
	ddb := &cliFakeDynamo{tables: map[string]bool{}}
	ec2Mock := &cliFakeEC2{}
	return awsinstaller.Clients{
		STS:      cliFakeSTS{},
		IAM:      iamClient,
		DynamoDB: ddb,
		EC2:      ec2Mock,
		SSM:      &cliFakeSSM{},
		Lambda:   &cliFakeLambda{},
	}, ddb, ec2Mock
}

func TestAWSPolicyAndTemplateCommands(t *testing.T) {
	t.Parallel()

	var stdout bytes.Buffer
	deps := cliDeps{
		getenv:  func(string) string { return "" },
		stdin:   strings.NewReader(""),
		stdout:  &stdout,
		stderr:  &bytes.Buffer{},
		homeDir: t.TempDir(),
		workDir: t.TempDir(),
	}

	if err := runCLI(context.Background(), []string{"aws", "policy", "--region", "ap-south-1", "--account-id", "123456789012"}, deps); err != nil {
		t.Fatalf("aws policy stdout: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &parsed); err != nil {
		t.Fatalf("aws policy output invalid JSON: %v\n%s", err, stdout.String())
	}
	if !strings.Contains(stdout.String(), "arn:aws:lambda:ap-south-1:123456789012:function:*-controller") {
		t.Fatalf("expected scoped Lambda ARN in policy output:\n%s", stdout.String())
	}

	policyOutPath := filepath.Join(t.TempDir(), "policy.json")
	stdout.Reset()
	if err := runCLI(context.Background(), []string{"aws", "policy", "--out", policyOutPath}, deps); err != nil {
		t.Fatalf("aws policy --out: %v", err)
	}
	diskPolicy, err := os.ReadFile(policyOutPath)
	if err != nil {
		t.Fatalf("read policy --out: %v", err)
	}
	if !strings.Contains(string(diskPolicy), "ec2:RunInstances") {
		t.Fatalf("expected ec2:RunInstances in written policy file:\n%s", string(diskPolicy))
	}

	stdout.Reset()
	if err := runCLI(context.Background(), []string{"aws", "template"}, deps); err != nil {
		t.Fatalf("aws template stdout: %v", err)
	}
	repoTemplate, err := os.ReadFile(filepath.Join("..", "docs", "aws", "deployer-iam.yaml"))
	if err != nil {
		t.Fatalf("read repo CloudFormation template: %v", err)
	}
	if stdout.String() != string(repoTemplate) {
		t.Fatalf("aws template stdout differs from docs/aws/deployer-iam.yaml")
	}

	tplOutPath := filepath.Join(t.TempDir(), "deployer.yaml")
	stdout.Reset()
	if err := runCLI(context.Background(), []string{"aws", "template", "--region", "us-west-2", "--out", tplOutPath}, deps); err != nil {
		t.Fatalf("aws template --out: %v", err)
	}
	if !strings.Contains(stdout.String(), "https://us-west-2.console.aws.amazon.com/cloudformation/home?region=us-west-2#/stacks/create/template") {
		t.Fatalf("expected CloudFormation Console URL in output:\n%s", stdout.String())
	}
}

func TestAWSCheckCommandPassDeniedAndNoCredentials(t *testing.T) {
	t.Parallel()

	iamMock := newSetupFakeIAM()
	clients, _, _ := newTestAWSClients(iamMock)

	var stdout bytes.Buffer
	deps := cliDeps{
		getenv:        func(string) string { return "" },
		stdin:         strings.NewReader(""),
		stdout:        &stdout,
		stderr:        &bytes.Buffer{},
		homeDir:       t.TempDir(),
		workDir:       t.TempDir(),
		newAWSClients: func(context.Context, string, string) (awsinstaller.Clients, error) { return clients, nil },
	}

	if err := runCLI(context.Background(), []string{"aws", "check", "--region", "ap-south-1"}, deps); err != nil {
		t.Fatalf("aws check pass failed: %v\n%s", err, stdout.String())
	}
	if !strings.Contains(stdout.String(), "ready for Hosted Orca") {
		t.Fatalf("expected ready message:\n%s", stdout.String())
	}

	iamMock.deniedAction = "ec2:RunInstances"
	stdout.Reset()
	err := runCLI(context.Background(), []string{"aws", "check", "--region", "ap-south-1"}, deps)
	if !errors.Is(err, awsinstaller.ErrMissingPermissions) {
		t.Fatalf("expected ErrMissingPermissions, got %v", err)
	}
	if !strings.Contains(stdout.String(), "ec2:RunInstances") || !strings.Contains(stdout.String(), "orca-host aws policy") {
		t.Fatalf("expected missing action and remediation output:\n%s", stdout.String())
	}

	stdout.Reset()
	deps.newAWSClients = func(context.Context, string, string) (awsinstaller.Clients, error) {
		return awsinstaller.Clients{}, errors.New("no EC2 IMDS role found")
	}
	err = runCLI(context.Background(), []string{"aws", "check"}, deps)
	if !errors.Is(err, awsinstaller.ErrNoCredentials) {
		t.Fatalf("expected ErrNoCredentials, got %v", err)
	}
	if !strings.Contains(stdout.String(), "orca-host aws setup") {
		t.Fatalf("expected setup guidance:\n%s", stdout.String())
	}
}

func TestAWSSetupCloudFormationAndProvisionPreserveExistingProfiles(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	awsDir := filepath.Join(home, ".aws")
	if err := os.MkdirAll(awsDir, 0o700); err != nil {
		t.Fatalf("mkdir .aws: %v", err)
	}
	credsPath := filepath.Join(awsDir, "credentials")
	configPath := filepath.Join(awsDir, "config")
	if err := os.WriteFile(credsPath, []byte("[default]\naws_access_key_id = AKIADEFAULT\naws_secret_access_key = default-secret\n"), 0o600); err != nil {
		t.Fatalf("write seed creds: %v", err)
	}
	if err := os.WriteFile(configPath, []byte("[default]\nregion = us-east-1\n"), 0o600); err != nil {
		t.Fatalf("write seed config: %v", err)
	}

	workDir := t.TempDir()
	tplPath := filepath.Join(workDir, "deployer-stack.yaml")
	iamMock := newSetupFakeIAM()
	clients, _, _ := newTestAWSClients(iamMock)

	var stdout bytes.Buffer
	deps := cliDeps{
		getenv:  func(string) string { return "" },
		stdin:   strings.NewReader("AKIACFKEY1234567890\ncf-secret-value\n"),
		stdout:  &stdout,
		stderr:  &bytes.Buffer{},
		homeDir: home,
		workDir: workDir,
		newAWSStaticClients: func(_ context.Context, _ string, keyID, secretKey, _ string) (awsinstaller.Clients, error) {
			if keyID != "AKIACFKEY1234567890" || secretKey != "cf-secret-value" {
				return awsinstaller.Clients{}, errors.New("unexpected static credentials")
			}
			return clients, nil
		},
	}

	if err := runCLI(context.Background(), []string{
		"aws", "setup",
		"--method", "cloudformation",
		"--region", "ap-south-1",
		"--template-out", tplPath,
	}, deps); err != nil {
		t.Fatalf("aws setup cloudformation: %v\n%s", err, stdout.String())
	}

	tplBytes, err := os.ReadFile(tplPath)
	if err != nil {
		t.Fatalf("read written template: %v", err)
	}
	if string(tplBytes) != awsinstaller.RenderCloudFormationTemplateYAML() {
		t.Fatal("written template file differs from RenderCloudFormationTemplateYAML")
	}

	credsBytes, err := os.ReadFile(credsPath)
	if err != nil {
		t.Fatalf("read creds: %v", err)
	}
	credsText := string(credsBytes)
	if !strings.Contains(credsText, "[default]\naws_access_key_id = AKIADEFAULT") || !strings.Contains(credsText, "[hosted-orca]\naws_access_key_id = AKIACFKEY1234567890") {
		t.Fatalf("unexpected credentials file contents:\n%s", credsText)
	}

	// Provision mode uses admin profile and writes target profile without touching admin.
	if err := os.WriteFile(credsPath, append(credsBytes, []byte("\n[admin]\naws_access_key_id = AKIAADMIN\naws_secret_access_key = admin-secret\n")...), 0o600); err != nil {
		t.Fatalf("append admin profile: %v", err)
	}

	stdout.Reset()
	var seenAdminProfile string
	deps.stdin = strings.NewReader("")
	deps.newAWSClients = func(_ context.Context, _ string, profile string) (awsinstaller.Clients, error) {
		seenAdminProfile = profile
		return clients, nil
	}
	deps.newAWSStaticClients = func(_ context.Context, _ string, keyID, secretKey, _ string) (awsinstaller.Clients, error) {
		if keyID != "AKIACLITEST123456789" || secretKey != "cli-secret-test-value" {
			return awsinstaller.Clients{}, errors.New("unexpected minted keys")
		}
		return clients, nil
	}

	if err := runCLI(context.Background(), []string{
		"aws", "setup",
		"--method", "provision",
		"--admin-profile", "admin",
		"--region", "us-west-2",
	}, deps); err != nil {
		t.Fatalf("aws setup provision: %v\n%s", err, stdout.String())
	}
	if seenAdminProfile != "admin" {
		t.Fatalf("expected admin profile passed to newAWSClients, got %q", seenAdminProfile)
	}
	if len(iamMock.createdUsers) != 1 || iamMock.createdUsers[0] != awsinstaller.DefaultDeployerUserName {
		t.Fatalf("expected IAM user %s created, got %v", awsinstaller.DefaultDeployerUserName, iamMock.createdUsers)
	}
	updatedCredsBytes, _ := os.ReadFile(credsPath)
	updatedCreds := string(updatedCredsBytes)
	if !strings.Contains(updatedCreds, "[admin]\naws_access_key_id = AKIAADMIN") || !strings.Contains(updatedCreds, "[hosted-orca]\naws_access_key_id = AKIACLITEST123456789") {
		t.Fatalf("expected [admin] preserved and [hosted-orca] updated:\n%s", updatedCreds)
	}
}

func TestDeployAWSPreFlightErrorsAndInlineTTYRecovery(t *testing.T) {
	t.Parallel()

	zipPath := makeTestZipFile(t)

	// 1. Non-TTY ErrNoCredentials fails fast with setup hint.
	iamOk := newSetupFakeIAM()
	_, ddbNoCreds, ec2NoCreds := newTestAWSClients(iamOk)
	var stderr bytes.Buffer
	depsNoCreds := cliDeps{
		getenv: func(string) string { return "" },
		stdin:  strings.NewReader(""),
		stdout: &bytes.Buffer{},
		stderr: &stderr,
		newAWSClients: func(context.Context, string, string) (awsinstaller.Clients, error) {
			return awsinstaller.Clients{}, errors.New("unable to locate credentials")
		},
		configPath: filepath.Join(t.TempDir(), "config.json"),
		homeDir:    t.TempDir(),
		workDir:    t.TempDir(),
	}
	err := runCLI(context.Background(), []string{"deploy", "--provider", "aws", "--region", "ap-south-1", "--controller-zip", zipPath}, depsNoCreds)
	if !errors.Is(err, awsinstaller.ErrNoCredentials) || !strings.Contains(err.Error(), "orca-host aws setup") {
		t.Fatalf("expected ErrNoCredentials with setup hint, got %v", err)
	}
	if len(ddbNoCreds.tables) != 0 || ec2NoCreds.hostID != "" {
		t.Fatal("deploy should not provision resources when credentials are missing")
	}

	// 2. Missing IAM permissions stops pre-flight before creating DynamoDB table or EC2 instance.
	iamMissing := newSetupFakeIAM()
	iamMissing.deniedAction = "lambda:CreateFunction"
	clientsMissing, ddbMissing, ec2Missing := newTestAWSClients(iamMissing)
	stderr.Reset()
	depsMissing := cliDeps{
		getenv:        func(string) string { return "" },
		stdin:         strings.NewReader(""),
		stdout:        &bytes.Buffer{},
		stderr:        &stderr,
		newAWSClients: func(context.Context, string, string) (awsinstaller.Clients, error) { return clientsMissing, nil },
		configPath:    filepath.Join(t.TempDir(), "config.json"),
		homeDir:       t.TempDir(),
		workDir:       t.TempDir(),
	}
	err = runCLI(context.Background(), []string{"deploy", "--provider", "aws", "--region", "ap-south-1", "--controller-zip", zipPath}, depsMissing)
	if !errors.Is(err, awsinstaller.ErrMissingPermissions) {
		t.Fatalf("expected ErrMissingPermissions, got %v", err)
	}
	if !strings.Contains(stderr.String(), "lambda:CreateFunction") {
		t.Fatalf("expected missing action on stderr:\n%s", stderr.String())
	}
	if len(ddbMissing.tables) != 0 || ec2Missing.hostID != "" {
		t.Fatal("deploy should not create DynamoDB/EC2 resources when pre-flight fails")
	}

	// 3. Interactive TTY offers inline setup on ErrNoCredentials and resumes deploy seamlessly.
	home := t.TempDir()
	workDir := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	clientsOk, _, _ := newTestAWSClients(newSetupFakeIAM())

	var out bytes.Buffer
	depsTTY := cliDeps{
		getenv: func(string) string { return "" },
		stdin:  strings.NewReader("y\ncloudformation\nAKIATTYTEST12345678\ntty-secret-value\n"),
		stdout: &out,
		stderr: &out,
		isTTY:  func(io.Reader, io.Writer) bool { return true },
		newAWSClients: func(_ context.Context, _ string, profile string) (awsinstaller.Clients, error) {
			credsFile, cfgFile, _ := awsinstaller.AWSCredentialsPaths(home, nil)
			if profile == awsinstaller.DefaultProfileName && awsinstaller.HasLocalAWSProfile(credsFile, cfgFile, profile) {
				return clientsOk, nil
			}
			return awsinstaller.Clients{}, errors.New("no EC2 IMDS role found")
		},
		newAWSStaticClients: func(_ context.Context, _ string, keyID, secretKey, _ string) (awsinstaller.Clients, error) {
			if keyID != "AKIATTYTEST12345678" || secretKey != "tty-secret-value" {
				return awsinstaller.Clients{}, errors.New("unexpected TTY setup keys")
			}
			return clientsOk, nil
		},
		configPath: cfgPath,
		homeDir:    home,
		workDir:    workDir,
	}

	if err := runCLI(context.Background(), []string{
		"deploy",
		"--provider", "aws",
		"--name", "ttyaws",
		"--region", "ap-south-1",
		"--controller-zip", zipPath,
		"--skip-host-bootstrap",
	}, depsTTY); err != nil {
		t.Fatalf("deploy with inline TTY setup failed: %v\n%s", err, out.String())
	}

	cfg, err := userconfig.Load(cfgPath)
	if err != nil {
		t.Fatalf("load saved config: %v", err)
	}
	inst, err := cfg.Resolve("ttyaws")
	if err != nil {
		t.Fatalf("resolve ttyaws: %v", err)
	}
	if inst.AWSProfile != awsinstaller.DefaultProfileName || inst.HostID != "i-cli1" {
		t.Fatalf("unexpected installation after TTY recovery: %+v", inst)
	}
}
