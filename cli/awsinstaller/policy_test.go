package awsinstaller

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderDeployerPolicyJSON(t *testing.T) {
	t.Parallel()

	scoped, err := RenderDeployerPolicyJSON("ap-south-1", "123456789012")
	if err != nil {
		t.Fatalf("RenderDeployerPolicyJSON(scoped): %v", err)
	}

	var parsed struct {
		Version   string `json:"Version"`
		Statement []struct {
			Sid      string   `json:"Sid"`
			Effect   string   `json:"Effect"`
			Action   []string `json:"Action"`
			Resource any      `json:"Resource"`
		} `json:"Statement"`
	}
	if err := json.Unmarshal([]byte(scoped), &parsed); err != nil {
		t.Fatalf("unmarshal policy JSON: %v", err)
	}
	if parsed.Version != "2012-10-17" {
		t.Fatalf("Version = %q, want 2012-10-17", parsed.Version)
	}
	if len(parsed.Statement) == 0 {
		t.Fatal("expected non-empty Statement list")
	}

	seenActions := map[string]bool{}
	for _, st := range parsed.Statement {
		if st.Effect != "Allow" {
			t.Fatalf("statement %s Effect = %q, want Allow", st.Sid, st.Effect)
		}
		for _, a := range st.Action {
			seenActions[a] = true
		}
	}
	for _, probe := range RequiredPermissionProbes("ap-south-1", "123456789012") {
		for _, action := range probe.Actions {
			if !seenActions[action] {
				t.Errorf("policy JSON missing required probe action %q", action)
			}
		}
	}
	for _, wantSubstr := range []string{
		"arn:aws:lambda:ap-south-1:123456789012:function:*-controller",
		"arn:aws:dynamodb:ap-south-1:123456789012:table/*-controller-state",
		"arn:aws:iam::123456789012:role/*-host-role",
	} {
		if !strings.Contains(scoped, wantSubstr) {
			t.Errorf("expected scoped ARN %q in policy JSON", wantSubstr)
		}
	}

	wildcard, err := RenderDeployerPolicyJSON("", "")
	if err != nil {
		t.Fatalf("RenderDeployerPolicyJSON(wildcard): %v", err)
	}
	if !strings.Contains(wildcard, "arn:aws:lambda:*:*:function:*-controller") {
		t.Fatalf("expected wildcard ARN in unscoped policy JSON, got:\n%s", wildcard)
	}
}

func TestRenderCloudFormationTemplateYAMLMatchesRepoFile(t *testing.T) {
	t.Parallel()

	rendered := RenderCloudFormationTemplateYAML()
	for _, want := range []string{
		"AWSTemplateFormatVersion: '2010-09-09'",
		"Type: AWS::IAM::User",
		"Type: AWS::IAM::ManagedPolicy",
		"Type: AWS::IAM::AccessKey",
		"Outputs:",
		"AccessKeyId:",
		"SecretAccessKey:",
	} {
		if !strings.Contains(rendered, want) {
			t.Errorf("rendered CloudFormation YAML missing %q", want)
		}
	}
	for _, probe := range RequiredPermissionProbes("ap-south-1", "123456789012") {
		for _, action := range probe.Actions {
			if !strings.Contains(rendered, action) {
				t.Errorf("rendered CloudFormation YAML missing action %q", action)
			}
		}
	}

	repoTemplatePath := filepath.Join("..", "..", "docs", "aws", "deployer-iam.yaml")
	diskBytes, err := os.ReadFile(repoTemplatePath)
	if err != nil {
		t.Fatalf("read %s: %v", repoTemplatePath, err)
	}
	if string(diskBytes) != rendered {
		t.Fatalf("%s differs from RenderCloudFormationTemplateYAML(); keep them identical", repoTemplatePath)
	}
}

func TestCloudFormationConsoleURL(t *testing.T) {
	t.Parallel()

	uploadURL := CloudFormationConsoleURL("ap-south-1", "")
	wantUpload := "https://ap-south-1.console.aws.amazon.com/cloudformation/home?region=ap-south-1#/stacks/create/template"
	if uploadURL != wantUpload {
		t.Fatalf("upload URL = %q, want %q", uploadURL, wantUpload)
	}

	quickURL := CloudFormationConsoleURL("", "https://my-bucket.s3.amazonaws.com/deployer-iam.yaml")
	if !strings.Contains(quickURL, "#/stacks/quickcreate?templateURL=https%3A%2F%2Fmy-bucket.s3.amazonaws.com%2Fdeployer-iam.yaml") {
		t.Fatalf("unexpected quickcreate URL: %q", quickURL)
	}
	if !strings.Contains(quickURL, "stackName=hosted-orca-deployer") {
		t.Fatalf("expected stackName in quickcreate URL: %q", quickURL)
	}
}
