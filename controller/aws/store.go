package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	awsclient "github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/hosted-orca/controller/hostprovider"
	"github.com/hosted-orca/controller/store"
)

const (
	dynamoPartitionKey = "pk"
	dynamoStateKey     = "controller_state"
	dynamoPayloadAttr  = "payload"
	dynamoVersionAttr  = "version"
	dynamoOpTimeout    = 10 * time.Second
	dynamoMaxRetries   = 3
)

// DynamoDBAPI defines the DynamoDB operations used by DynamoStore.
type DynamoDBAPI interface {
	GetItem(ctx context.Context, params *dynamodb.GetItemInput, optFns ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	PutItem(ctx context.Context, params *dynamodb.PutItemInput, optFns ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
}

// DynamoStore persists Lifecycle Controller state in a single DynamoDB item
// with strongly consistent reads and optimistic version checks.
type DynamoStore struct {
	client    DynamoDBAPI
	tableName string
	opTimeout time.Duration
}

var _ store.StateStore = (*DynamoStore)(nil)

// NewDynamoStore creates a StateStore backed by tableName in DynamoDB.
func NewDynamoStore(client DynamoDBAPI, tableName string) *DynamoStore {
	return &DynamoStore{
		client:    client,
		tableName: strings.TrimSpace(tableName),
		opTimeout: dynamoOpTimeout,
	}
}

// SeedHostMetadata persists Orca Host instance and volume IDs when not already set.
func (s *DynamoStore) SeedHostMetadata(hostID, volumeID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), s.opTimeout)
	defer cancel()

	return s.mutate(ctx, func(st *store.PersistedState) (bool, error) {
		changed := false
		if st.HostID == "" && hostID != "" {
			st.HostID = hostID
			changed = true
		}
		if st.VolumeID == "" && volumeID != "" {
			st.VolumeID = volumeID
			changed = true
		}
		return changed, nil
	})
}

// SeedPairingSecret activates secret once if its hash differs from the last seeded secret.
func (s *DynamoStore) SeedPairingSecret(secret string) error {
	if secret == "" {
		return nil
	}
	return s.SeedPairingSecretHash(store.HashSecret(secret))
}

// SeedPairingSecretHash activates a pre-hashed pairing secret once if it differs
// from the last seeded secret hash.
func (s *DynamoStore) SeedPairingSecretHash(secretHash string) error {
	if secretHash == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.opTimeout)
	defer cancel()

	return s.mutate(ctx, func(st *store.PersistedState) (bool, error) {
		if st.SeededPairingSecretHash == secretHash {
			return false, nil
		}
		st.PairingSecretHash = secretHash
		st.SeededPairingSecretHash = secretHash
		return true, nil
	})
}

// HostMetadata returns the persisted Orca Host instance and volume IDs.
func (s *DynamoStore) HostMetadata() (hostID string, volumeID string) {
	ctx, cancel := context.WithTimeout(context.Background(), s.opTimeout)
	defer cancel()

	st, _, err := s.load(ctx)
	if err != nil {
		log.Printf("DynamoStore.HostMetadata error: %v", err)
		return "", ""
	}
	return st.HostID, st.VolumeID
}

// RecordHostReplacement updates the active Orca Host instance and volume IDs and
// saves the previous resource IDs until explicit deletion confirmation.
func (s *DynamoStore) RecordHostReplacement(next, prev hostprovider.HostRef) error {
	if next.HostID == "" || next.VolumeID == "" {
		return errors.New("new host ID and volume ID are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.opTimeout)
	defer cancel()

	return s.mutate(ctx, func(st *store.PersistedState) (bool, error) {
		st.HostID = next.HostID
		st.VolumeID = next.VolumeID
		if prev.HostID != "" || prev.VolumeID != "" {
			st.PendingReplacedHost = &store.PendingReplacedHost{
				HostID:   prev.HostID,
				VolumeID: prev.VolumeID,
			}
		} else {
			st.PendingReplacedHost = nil
		}
		return true, nil
	})
}

// PendingReplacement returns the previous Orca Host instance and volume IDs
// waiting for explicit deletion confirmation.
func (s *DynamoStore) PendingReplacement() (hostID string, volumeID string, hasPending bool) {
	ctx, cancel := context.WithTimeout(context.Background(), s.opTimeout)
	defer cancel()

	st, _, err := s.load(ctx)
	if err != nil {
		log.Printf("DynamoStore.PendingReplacement error: %v", err)
		return "", "", false
	}
	if st.PendingReplacedHost == nil {
		return "", "", false
	}
	if st.PendingReplacedHost.HostID == "" && st.PendingReplacedHost.VolumeID == "" {
		return "", "", false
	}
	return st.PendingReplacedHost.HostID, st.PendingReplacedHost.VolumeID, true
}

// ClearPendingReplacement removes the pending replaced Orca Host IDs after deletion.
func (s *DynamoStore) ClearPendingReplacement() error {
	ctx, cancel := context.WithTimeout(context.Background(), s.opTimeout)
	defer cancel()

	return s.mutate(ctx, func(st *store.PersistedState) (bool, error) {
		if st.PendingReplacedHost == nil {
			return false, nil
		}
		st.PendingReplacedHost = nil
		return true, nil
	})
}

// ExchangePairingSecret validates a one-time pairing secret, invalidates it,
// and saves a fresh single-device bearer session token hash.
func (s *DynamoStore) ExchangePairingSecret(secret string) (string, error) {
	if secret == "" {
		return "", store.ErrInvalidPairingSecret
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.opTimeout)
	defer cancel()

	var issuedToken string
	err := s.mutate(ctx, func(st *store.PersistedState) (bool, error) {
		if st.PairingSecretHash == "" {
			return false, store.ErrInvalidPairingSecret
		}
		if !store.ConstantTimeHashMatch(store.HashSecret(secret), st.PairingSecretHash) {
			return false, store.ErrInvalidPairingSecret
		}
		token, err := store.GenerateToken()
		if err != nil {
			return false, fmt.Errorf("generate session token: %w", err)
		}
		issuedToken = token
		st.PairingSecretHash = ""
		st.SessionTokenHash = store.HashSecret(token)
		return true, nil
	})
	if err != nil {
		return "", err
	}
	return issuedToken, nil
}

// ValidateSessionToken reports whether token matches the active Controller Pairing session.
func (s *DynamoStore) ValidateSessionToken(token string) bool {
	if token == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.opTimeout)
	defer cancel()

	st, _, err := s.load(ctx)
	if err != nil {
		log.Printf("DynamoStore.ValidateSessionToken error: %v", err)
		return false
	}
	if st.SessionTokenHash == "" {
		return false
	}
	return store.ConstantTimeHashMatch(store.HashSecret(token), st.SessionTokenHash)
}

func (s *DynamoStore) mutate(ctx context.Context, fn func(*store.PersistedState) (bool, error)) error {
	for attempt := 0; attempt < dynamoMaxRetries; attempt++ {
		st, version, err := s.load(ctx)
		if err != nil {
			return err
		}
		changed, err := fn(&st)
		if err != nil {
			return err
		}
		if !changed {
			return nil
		}
		err = s.save(ctx, st, version)
		if err == nil {
			return nil
		}
		if isAPIErrorCode(err, "ConditionalCheckFailedException") && attempt+1 < dynamoMaxRetries {
			continue
		}
		return err
	}
	return errors.New("exceeded dynamodb optimistic concurrency retries")
}

func (s *DynamoStore) load(ctx context.Context) (store.PersistedState, int64, error) {
	if s.client == nil {
		return store.PersistedState{}, 0, errors.New("dynamodb client is not configured")
	}
	if s.tableName == "" {
		return store.PersistedState{}, 0, errors.New("dynamodb table name is required")
	}

	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      awsclient.String(s.tableName),
		ConsistentRead: awsclient.Bool(true),
		Key: map[string]ddbtypes.AttributeValue{
			dynamoPartitionKey: &ddbtypes.AttributeValueMemberS{Value: dynamoStateKey},
		},
	})
	if err != nil {
		return store.PersistedState{}, 0, fmt.Errorf("dynamodb get controller state: %w", err)
	}
	if len(out.Item) == 0 {
		return store.PersistedState{}, 0, nil
	}

	var st store.PersistedState
	if payloadAttr, ok := out.Item[dynamoPayloadAttr].(*ddbtypes.AttributeValueMemberS); ok && payloadAttr.Value != "" {
		if err := json.Unmarshal([]byte(payloadAttr.Value), &st); err != nil {
			return store.PersistedState{}, 0, fmt.Errorf("decode controller state: %w", err)
		}
	}

	var version int64
	if versionAttr, ok := out.Item[dynamoVersionAttr].(*ddbtypes.AttributeValueMemberN); ok && versionAttr.Value != "" {
		parsed, err := strconv.ParseInt(versionAttr.Value, 10, 64)
		if err != nil {
			return store.PersistedState{}, 0, fmt.Errorf("parse controller state version: %w", err)
		}
		version = parsed
	}

	return st, version, nil
}

func (s *DynamoStore) save(ctx context.Context, st store.PersistedState, expectedVersion int64) error {
	payload, err := json.Marshal(st)
	if err != nil {
		return fmt.Errorf("encode controller state: %w", err)
	}

	nextVersion := expectedVersion + 1
	input := &dynamodb.PutItemInput{
		TableName: awsclient.String(s.tableName),
		Item: map[string]ddbtypes.AttributeValue{
			dynamoPartitionKey: &ddbtypes.AttributeValueMemberS{Value: dynamoStateKey},
			dynamoPayloadAttr:  &ddbtypes.AttributeValueMemberS{Value: string(payload)},
			dynamoVersionAttr:  &ddbtypes.AttributeValueMemberN{Value: strconv.FormatInt(nextVersion, 10)},
		},
	}
	if expectedVersion == 0 {
		input.ConditionExpression = awsclient.String("attribute_not_exists(pk)")
	} else {
		input.ConditionExpression = awsclient.String("version = :expected")
		input.ExpressionAttributeValues = map[string]ddbtypes.AttributeValue{
			":expected": &ddbtypes.AttributeValueMemberN{Value: strconv.FormatInt(expectedVersion, 10)},
		}
	}

	if _, err := s.client.PutItem(ctx, input); err != nil {
		return fmt.Errorf("dynamodb put controller state: %w", err)
	}
	return nil
}
