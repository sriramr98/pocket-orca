package awsinstaller

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	awsclient "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

type stubSTS struct {
	arn     string
	account string
	err     error
}

func (s stubSTS) GetCallerIdentity(_ context.Context, _ *sts.GetCallerIdentityInput, _ ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &sts.GetCallerIdentityOutput{
		Account: awsclient.String(s.account),
		Arn:     awsclient.String(s.arn),
		UserId:  awsclient.String("AIDAEXAMPLE"),
	}, nil
}

type preflightIAM struct {
	*fakeIAM
	simCalls        []*iam.SimulatePrincipalPolicyInput
	simDeniedAction string
	simErr          error
	users           map[string]string
	policies        map[string]string
	policyVersions  map[string][]iamtypes.PolicyVersion
	attached        map[string][]string
	accessKeys      map[string]int
}

func newPreflightIAM() *preflightIAM {
	return &preflightIAM{
		fakeIAM:        newFakeIAM(nil),
		users:          map[string]string{},
		policies:       map[string]string{},
		policyVersions: map[string][]iamtypes.PolicyVersion{},
		attached:       map[string][]string{},
		accessKeys:     map[string]int{},
	}
}

func (f *preflightIAM) SimulatePrincipalPolicy(_ context.Context, in *iam.SimulatePrincipalPolicyInput, _ ...func(*iam.Options)) (*iam.SimulatePrincipalPolicyOutput, error) {
	f.simCalls = append(f.simCalls, in)
	if f.simErr != nil {
		return nil, f.simErr
	}
	var out []iamtypes.EvaluationResult
	for _, action := range in.ActionNames {
		a := action
		decision := iamtypes.PolicyEvaluationDecisionTypeAllowed
		if f.simDeniedAction != "" && a == f.simDeniedAction {
			decision = iamtypes.PolicyEvaluationDecisionTypeImplicitDeny
		}
		out = append(out, iamtypes.EvaluationResult{
			EvalActionName: &a,
			EvalDecision:   decision,
		})
	}
	return &iam.SimulatePrincipalPolicyOutput{EvaluationResults: out}, nil
}

func (f *preflightIAM) GetUser(_ context.Context, in *iam.GetUserInput, _ ...func(*iam.Options)) (*iam.GetUserOutput, error) {
	name := awsclient.ToString(in.UserName)
	arn, ok := f.users[name]
	if !ok {
		return nil, fakeAPIError{code: "NoSuchEntity", message: "user missing"}
	}
	return &iam.GetUserOutput{User: &iamtypes.User{UserName: awsString(name), Arn: awsString(arn)}}, nil
}

func (f *preflightIAM) CreateUser(_ context.Context, in *iam.CreateUserInput, _ ...func(*iam.Options)) (*iam.CreateUserOutput, error) {
	name := awsclient.ToString(in.UserName)
	arn := "arn:aws:iam::123456789012:user/" + name
	f.users[name] = arn
	return &iam.CreateUserOutput{User: &iamtypes.User{UserName: awsString(name), Arn: awsString(arn)}}, nil
}

func (f *preflightIAM) GetPolicy(_ context.Context, in *iam.GetPolicyInput, _ ...func(*iam.Options)) (*iam.GetPolicyOutput, error) {
	arn := awsclient.ToString(in.PolicyArn)
	if _, ok := f.policies[arn]; !ok {
		return nil, fakeAPIError{code: "NoSuchEntity", message: "policy missing"}
	}
	return &iam.GetPolicyOutput{Policy: &iamtypes.Policy{Arn: awsString(arn), PolicyName: awsString("policy")}}, nil
}

func (f *preflightIAM) CreatePolicy(_ context.Context, in *iam.CreatePolicyInput, _ ...func(*iam.Options)) (*iam.CreatePolicyOutput, error) {
	name := awsclient.ToString(in.PolicyName)
	arn := "arn:aws:iam::123456789012:policy/" + name
	f.policies[arn] = awsclient.ToString(in.PolicyDocument)
	f.policyVersions[arn] = []iamtypes.PolicyVersion{{
		VersionId:        awsString("v1"),
		IsDefaultVersion: true,
		CreateDate:       awsclient.Time(time.Unix(100, 0)),
	}}
	return &iam.CreatePolicyOutput{Policy: &iamtypes.Policy{Arn: awsString(arn), PolicyName: awsString(name)}}, nil
}

func (f *preflightIAM) ListPolicyVersions(_ context.Context, in *iam.ListPolicyVersionsInput, _ ...func(*iam.Options)) (*iam.ListPolicyVersionsOutput, error) {
	return &iam.ListPolicyVersionsOutput{Versions: f.policyVersions[awsclient.ToString(in.PolicyArn)]}, nil
}

func (f *preflightIAM) CreatePolicyVersion(_ context.Context, in *iam.CreatePolicyVersionInput, _ ...func(*iam.Options)) (*iam.CreatePolicyVersionOutput, error) {
	arn := awsclient.ToString(in.PolicyArn)
	f.policies[arn] = awsclient.ToString(in.PolicyDocument)
	nextID := fmt.Sprintf("v%d", len(f.policyVersions[arn])+1)
	f.policyVersions[arn] = append(f.policyVersions[arn], iamtypes.PolicyVersion{
		VersionId:        awsString(nextID),
		IsDefaultVersion: in.SetAsDefault,
		CreateDate:       awsclient.Time(time.Unix(int64(len(f.policyVersions[arn])*100), 0)),
	})
	return &iam.CreatePolicyVersionOutput{}, nil
}

func (f *preflightIAM) DeletePolicyVersion(_ context.Context, in *iam.DeletePolicyVersionInput, _ ...func(*iam.Options)) (*iam.DeletePolicyVersionOutput, error) {
	arn := awsclient.ToString(in.PolicyArn)
	delID := awsclient.ToString(in.VersionId)
	var kept []iamtypes.PolicyVersion
	for _, v := range f.policyVersions[arn] {
		if awsclient.ToString(v.VersionId) != delID {
			kept = append(kept, v)
		}
	}
	f.policyVersions[arn] = kept
	return &iam.DeletePolicyVersionOutput{}, nil
}

func (f *preflightIAM) AttachUserPolicy(_ context.Context, in *iam.AttachUserPolicyInput, _ ...func(*iam.Options)) (*iam.AttachUserPolicyOutput, error) {
	u := awsclient.ToString(in.UserName)
	f.attached[u] = append(f.attached[u], awsclient.ToString(in.PolicyArn))
	return &iam.AttachUserPolicyOutput{}, nil
}

func (f *preflightIAM) ListAccessKeys(_ context.Context, in *iam.ListAccessKeysInput, _ ...func(*iam.Options)) (*iam.ListAccessKeysOutput, error) {
	n := f.accessKeys[awsclient.ToString(in.UserName)]
	var meta []iamtypes.AccessKeyMetadata
	for i := 0; i < n; i++ {
		meta = append(meta, iamtypes.AccessKeyMetadata{AccessKeyId: awsString(fmt.Sprintf("AKIAEXISTING%d", i))})
	}
	return &iam.ListAccessKeysOutput{AccessKeyMetadata: meta}, nil
}

func (f *preflightIAM) CreateAccessKey(_ context.Context, in *iam.CreateAccessKeyInput, _ ...func(*iam.Options)) (*iam.CreateAccessKeyOutput, error) {
	u := awsclient.ToString(in.UserName)
	f.accessKeys[u]++
	return &iam.CreateAccessKeyOutput{
		AccessKey: &iamtypes.AccessKey{
			UserName:        awsString(u),
			AccessKeyId:     awsString("AKIACREATED123456789"),
			SecretAccessKey: awsString("created-secret-value"),
		},
	}, nil
}

type probeEC2 struct {
	*fakeEC2
	denyDescribe bool
}

func (p *probeEC2) DescribeVpcs(ctx context.Context, in *ec2.DescribeVpcsInput, optFns ...func(*ec2.Options)) (*ec2.DescribeVpcsOutput, error) {
	if p.denyDescribe {
		return nil, fakeAPIError{code: "UnauthorizedOperation", message: "not authorized"}
	}
	return p.fakeEC2.DescribeVpcs(ctx, in, optFns...)
}

type probeSSM struct {
	*fakeSSM
	denyGetParam bool
}

func (p *probeSSM) GetParameter(ctx context.Context, in *ssm.GetParameterInput, optFns ...func(*ssm.Options)) (*ssm.GetParameterOutput, error) {
	if p.denyGetParam {
		return nil, fakeAPIError{code: "AccessDeniedException", message: "denied"}
	}
	return p.fakeSSM.GetParameter(ctx, in, optFns...)
}

func TestClassifyCredentialError(t *testing.T) {
	t.Parallel()

	noCreds := ClassifyCredentialError(errors.New("failed to refresh cached credentials, no EC2 IMDS role found"))
	if !errors.Is(noCreds, ErrNoCredentials) {
		t.Fatalf("expected ErrNoCredentials, got %v", noCreds)
	}

	invalid := ClassifyCredentialError(fakeAPIError{code: "InvalidClientTokenId", message: "bad token"})
	if !errors.Is(invalid, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials, got %v", invalid)
	}
}

func TestCheckPermissionsSimulationAndAssumedRoleNormalization(t *testing.T) {
	t.Parallel()

	iamFake := newPreflightIAM()
	clients := Clients{
		STS: stubSTS{account: "123456789012", arn: "arn:aws:sts::123456789012:assumed-role/DeployRole/laptop-session"},
		IAM: iamFake,
	}

	report, err := CheckPermissions(context.Background(), clients, "ap-south-1")
	if err != nil {
		t.Fatalf("CheckPermissions allowed: %v", err)
	}
	if report.Mode != CheckModeSimulation {
		t.Fatalf("Mode = %q, want %q", report.Mode, CheckModeSimulation)
	}
	if report.Identity.SimulationARN != "arn:aws:iam::123456789012:role/DeployRole" {
		t.Fatalf("SimulationARN = %q, want IAM role ARN", report.Identity.SimulationARN)
	}
	if len(iamFake.simCalls) == 0 {
		t.Fatal("expected SimulatePrincipalPolicy calls")
	}

	iamFake.simDeniedAction = "ec2:RunInstances"
	report, err = CheckPermissions(context.Background(), clients, "ap-south-1")
	if !errors.Is(err, ErrMissingPermissions) {
		t.Fatalf("expected ErrMissingPermissions, got %v", err)
	}
	if len(report.Missing) != 1 || report.Missing[0].Action != "ec2:RunInstances" {
		t.Fatalf("unexpected Missing actions: %+v", report.Missing)
	}
}

func TestCheckPermissionsFallsBackToReadOnlyProbesAndDetectsDenials(t *testing.T) {
	t.Parallel()

	iamFake := newPreflightIAM()
	iamFake.simErr = fakeAPIError{code: "AccessDenied", message: "cannot simulate"}

	ec2Fake := &probeEC2{fakeEC2: &fakeEC2{}, denyDescribe: true}
	ssmFake := &probeSSM{fakeSSM: &fakeSSM{}, denyGetParam: true}

	clients := Clients{
		STS:      stubSTS{account: "123456789012", arn: "arn:aws:iam::123456789012:user/alice"},
		IAM:      iamFake,
		EC2:      ec2Fake,
		SSM:      ssmFake,
		DynamoDB: &fakeDynamo{tables: map[string]bool{}, deletedOrder: nil},
		Lambda:   &fakeLambda{},
	}

	report, err := CheckPermissions(context.Background(), clients, "ap-south-1")
	if !errors.Is(err, ErrMissingPermissions) {
		t.Fatalf("expected ErrMissingPermissions on denied probe, got %v", err)
	}
	if report.Mode != CheckModeProbe {
		t.Fatalf("Mode = %q, want %q", report.Mode, CheckModeProbe)
	}
	if len(report.Warnings) == 0 {
		t.Fatal("expected simulation fallback warning")
	}
	if len(report.Missing) < 2 {
		t.Fatalf("expected ec2 & ssm probe denials, got %+v", report.Missing)
	}
}

func TestCheckPermissionsProbeAllowsMissingResourcesWithoutDenial(t *testing.T) {
	t.Parallel()

	iamFake := newPreflightIAM()
	iamFake.simErr = fakeAPIError{code: "AccessDenied", message: "cannot simulate"}

	clients := Clients{
		STS:      stubSTS{account: "123456789012", arn: "arn:aws:iam::123456789012:user/alice"},
		IAM:      iamFake,
		EC2:      &fakeEC2{},
		SSM:      &fakeSSM{},
		DynamoDB: &fakeDynamo{tables: map[string]bool{}},
		Lambda:   &fakeLambda{},
	}

	report, err := CheckPermissions(context.Background(), clients, "ap-south-1")
	if err != nil {
		t.Fatalf("expected probe pass on ResourceNotFound/NoSuchEntity, got %v", err)
	}
	if report.Mode != CheckModeProbe || len(report.Missing) != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}

	// Ensure root credentials warn without calling SimulatePrincipalPolicy.
	iamFake.simCalls = nil
	rootClients := Clients{STS: stubSTS{account: "123456789012", arn: "arn:aws:iam::123456789012:root"}, IAM: iamFake}
	rootReport, err := CheckPermissions(context.Background(), rootClients, "")
	if err != nil || !rootReport.Identity.IsRoot || len(rootReport.Warnings) == 0 {
		t.Fatalf("unexpected root report: %+v, err=%v", rootReport, err)
	}
	if len(iamFake.simCalls) != 0 {
		t.Fatal("should not call SimulatePrincipalPolicy for root account")
	}
}

func TestProvisionDeployerUserCreatesAndUpdatesVersionsWithinLimit(t *testing.T) {
	t.Parallel()

	iamFake := newPreflightIAM()
	clients := Clients{
		STS: stubSTS{account: "123456789012", arn: "arn:aws:iam::123456789012:user/admin"},
		IAM: iamFake,
	}

	res, err := ProvisionDeployerUser(context.Background(), clients, ProvisionDeployerOptions{Region: "ap-south-1"})
	if err != nil {
		t.Fatalf("ProvisionDeployerUser(initial): %v", err)
	}
	if res.UserName != DefaultDeployerUserName || res.PolicyName != DefaultDeployerPolicyName {
		t.Fatalf("unexpected names: %+v", res)
	}
	if res.AccessKeyID == "" || res.SecretAccessKey == "" || res.PolicyUpdated {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(iamFake.attached[DefaultDeployerUserName]) != 1 {
		t.Fatalf("expected attached policy, got %v", iamFake.attached[DefaultDeployerUserName])
	}

	// Simulate 5 existing policy versions -> must prune oldest non-default version before creating new version.
	policyARN := "arn:aws:iam::123456789012:policy/" + DefaultDeployerPolicyName
	iamFake.policyVersions[policyARN] = []iamtypes.PolicyVersion{
		{VersionId: awsString("v1"), IsDefaultVersion: false, CreateDate: awsclient.Time(time.Unix(10, 0))},
		{VersionId: awsString("v2"), IsDefaultVersion: false, CreateDate: awsclient.Time(time.Unix(20, 0))},
		{VersionId: awsString("v3"), IsDefaultVersion: false, CreateDate: awsclient.Time(time.Unix(30, 0))},
		{VersionId: awsString("v4"), IsDefaultVersion: false, CreateDate: awsclient.Time(time.Unix(40, 0))},
		{VersionId: awsString("v5"), IsDefaultVersion: true, CreateDate: awsclient.Time(time.Unix(50, 0))},
	}

	res2, err := ProvisionDeployerUser(context.Background(), clients, ProvisionDeployerOptions{Region: "ap-south-1"})
	if err != nil {
		t.Fatalf("ProvisionDeployerUser(update): %v", err)
	}
	if !res2.PolicyUpdated {
		t.Fatal("expected PolicyUpdated=true on second run")
	}
	for _, v := range iamFake.policyVersions[policyARN] {
		if awsclient.ToString(v.VersionId) == "v1" {
			t.Fatal("expected oldest version v1 to be pruned")
		}
	}

	// Hitting AWS 2-key cap returns a clear error instead of overwriting.
	_, err = ProvisionDeployerUser(context.Background(), clients, ProvisionDeployerOptions{Region: "ap-south-1"})
	if err == nil || !strings.Contains(err.Error(), "already has 2 access keys") {
		t.Fatalf("expected 2-access-key limit error, got %v", err)
	}

	// WrapAccessDeniedError wraps access denial cleanly while passing through other errors.
	wrapped := WrapAccessDeniedError("create launch template", fakeAPIError{code: "UnauthorizedOperation", message: "nope"})
	if !IsAccessDeniedError(wrapped) || !strings.Contains(wrapped.Error(), "orca-host aws check") {
		t.Fatalf("unexpected wrapped error: %v", wrapped)
	}
	otherErr := errors.New("network reset")
	if WrapAccessDeniedError("op", otherErr) != otherErr {
		t.Fatal("non-access-denied error should pass through unchanged")
	}
}
