package aws_test

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	awsprovider "github.com/hosted-orca/controller/aws"
	"github.com/hosted-orca/controller/hostprovider"
	"github.com/hosted-orca/controller/store"
)

type fakeDynamoDB struct {
	mu               sync.Mutex
	item             map[string]ddbtypes.AttributeValue
	conflictOnceLeft int
}

func (f *fakeDynamoDB) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	if in.ConsistentRead == nil || !*in.ConsistentRead {
		return nil, errors.New("expected ConsistentRead=true")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.item == nil {
		return &dynamodb.GetItemOutput{}, nil
	}
	copied := make(map[string]ddbtypes.AttributeValue, len(f.item))
	for k, v := range f.item {
		copied[k] = v
	}
	return &dynamodb.GetItemOutput{Item: copied}, nil
}

func (f *fakeDynamoDB) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.conflictOnceLeft > 0 {
		f.conflictOnceLeft--
		return nil, fakeAPIError{code: "ConditionalCheckFailedException", message: "version mismatch"}
	}

	if f.item == nil {
		if in.ConditionExpression == nil || *in.ConditionExpression != "attribute_not_exists(pk)" {
			return nil, fakeAPIError{code: "ConditionalCheckFailedException", message: "expected attribute_not_exists"}
		}
	} else {
		curVerAttr, ok := f.item["version"].(*ddbtypes.AttributeValueMemberN)
		if !ok {
			return nil, errors.New("missing stored version")
		}
		expAttr, ok := in.ExpressionAttributeValues[":expected"].(*ddbtypes.AttributeValueMemberN)
		if !ok || expAttr.Value != curVerAttr.Value {
			return nil, fakeAPIError{code: "ConditionalCheckFailedException", message: "version conflict"}
		}
	}

	next := make(map[string]ddbtypes.AttributeValue, len(in.Item))
	for k, v := range in.Item {
		next[k] = v
	}
	f.item = next
	return &dynamodb.PutItemOutput{}, nil
}

func TestDynamoStoreLifecycleAndConcurrency(t *testing.T) {
	t.Parallel()

	ddb := &fakeDynamoDB{}
	st := awsprovider.NewDynamoStore(ddb, "orca-state")

	if err := st.SeedHostMetadata("i-1", "vol-1"); err != nil {
		t.Fatalf("SeedHostMetadata failed: %v", err)
	}
	if err := st.SeedPairingSecret("secret-1"); err != nil {
		t.Fatalf("SeedPairingSecret failed: %v", err)
	}

	// Simulate optimistic concurrency conflict on first write attempt.
	ddb.conflictOnceLeft = 1
	token, err := st.ExchangePairingSecret("secret-1")
	if err != nil {
		t.Fatalf("ExchangePairingSecret failed after conflict retry: %v", err)
	}
	if !st.ValidateSessionToken(token) {
		t.Fatal("expected token to validate")
	}
	if _, err := st.ExchangePairingSecret("secret-1"); !errors.Is(err, store.ErrInvalidPairingSecret) {
		t.Fatalf("expected ErrInvalidPairingSecret on reuse, got %v", err)
	}

	// Reopen a fresh DynamoStore instance (simulates a different Lambda warm container).
	st2 := awsprovider.NewDynamoStore(ddb, "orca-state")
	if err := st2.SeedHostMetadata("i-override", "vol-override"); err != nil {
		t.Fatalf("re-seed metadata failed: %v", err)
	}
	if err := st2.SeedPairingSecret("secret-1"); err != nil {
		t.Fatalf("re-seed same secret failed: %v", err)
	}
	hostID, volID := st2.HostMetadata()
	if hostID != "i-1" || volID != "vol-1" {
		t.Fatalf("expected original metadata (i-1, vol-1), got (%q, %q)", hostID, volID)
	}
	if _, err := st2.ExchangePairingSecret("secret-1"); !errors.Is(err, store.ErrInvalidPairingSecret) {
		t.Fatalf("expected consumed secret not to reactivate, got %v", err)
	}

	// Rotating pairing revokes the old session token.
	if err := st2.SeedPairingSecretHash(store.HashSecret("secret-2")); err != nil {
		t.Fatalf("SeedPairingSecretHash failed: %v", err)
	}
	token2, err := st2.ExchangePairingSecret("secret-2")
	if err != nil {
		t.Fatalf("ExchangePairingSecret secret-2 failed: %v", err)
	}
	if st.ValidateSessionToken(token) {
		t.Fatal("expected old session token to be invalidated")
	}
	if !st.ValidateSessionToken(token2) {
		t.Fatal("expected new session token to be valid on st1 too")
	}

	// Host Replacement state persistence.
	if err := st2.RecordHostReplacement(
		hostprovider.HostRef{HostID: "i-2", VolumeID: "vol-2"},
		hostprovider.HostRef{HostID: "i-1", VolumeID: "vol-1"},
	); err != nil {
		t.Fatalf("RecordHostReplacement failed: %v", err)
	}
	oldH, oldV, ok := st.PendingReplacement()
	if !ok || oldH != "i-1" || oldV != "vol-1" {
		t.Fatalf("unexpected PendingReplacement: %q %q %v", oldH, oldV, ok)
	}
	newH, newV := st.HostMetadata()
	if newH != "i-2" || newV != "vol-2" {
		t.Fatalf("unexpected HostMetadata after replacement: %q %q", newH, newV)
	}
	if err := st2.ClearPendingReplacement(); err != nil {
		t.Fatalf("ClearPendingReplacement failed: %v", err)
	}
	if _, _, ok := st.PendingReplacement(); ok {
		t.Fatal("expected pending replacement cleared")
	}

	ver := ddb.item["version"].(*ddbtypes.AttributeValueMemberN).Value
	parsedVer, err := strconv.Atoi(ver)
	if err != nil || parsedVer < 5 {
		t.Fatalf("expected version >= 5, got %q", ver)
	}
}
