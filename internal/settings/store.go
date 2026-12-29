// Package settings stores each device's desired settings in DynamoDB.
package settings

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

var ErrNotFound = errors.New("device has no settings")

// Record is the desired state of one device. The device is up to date when
// AckedVersion equals Version.
type Record struct {
	DeviceID     string         `dynamodbav:"device_id" json:"device_id"`
	Settings     map[string]any `dynamodbav:"settings" json:"settings"`
	Version      int64          `dynamodbav:"version" json:"version"`
	AckedVersion int64          `dynamodbav:"acked_version" json:"acked_version"`
	UpdatedAt    string         `dynamodbav:"updated_at" json:"updated_at"`
}

type Store struct {
	db    *dynamodb.Client
	table string
}

func NewStore(db *dynamodb.Client, table string) *Store {
	return &Store{db: db, table: table}
}

// Put replaces the desired settings and increments the version in a single
// atomic update, so concurrent writers always get distinct versions.
func (s *Store) Put(ctx context.Context, deviceID string, settings map[string]any) (Record, error) {
	value, err := attributevalue.Marshal(settings)
	if err != nil {
		return Record{}, fmt.Errorf("marshal settings: %w", err)
	}
	out, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: &s.table,
		Key:       key(deviceID),
		UpdateExpression: aws.String("SET #settings = :settings, updated_at = :now, " +
			"acked_version = if_not_exists(acked_version, :zero) ADD #version :one"),
		ExpressionAttributeNames: map[string]string{"#settings": "settings", "#version": "version"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":settings": value,
			":now":      &types.AttributeValueMemberS{Value: time.Now().UTC().Format(time.RFC3339)},
			":zero":     number(0),
			":one":      number(1),
		},
		ReturnValues: types.ReturnValueAllNew,
	})
	if err != nil {
		return Record{}, fmt.Errorf("update settings: %w", err)
	}
	return decode(out.Attributes)
}

// Get reads the latest record. The read is strongly consistent so that a
// reconnecting device cannot miss an update that was just written.
func (s *Store) Get(ctx context.Context, deviceID string) (Record, error) {
	out, err := s.db.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      &s.table,
		Key:            key(deviceID),
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return Record{}, fmt.Errorf("get settings: %w", err)
	}
	if out.Item == nil {
		return Record{}, ErrNotFound
	}
	return decode(out.Item)
}

// Ack records the version a device has applied. Acks that are older than the
// stored one, or for a version that was never issued, are ignored.
func (s *Store) Ack(ctx context.Context, deviceID string, version int64) error {
	_, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                &s.table,
		Key:                      key(deviceID),
		UpdateExpression:         aws.String("SET acked_version = :v"),
		ConditionExpression:      aws.String("acked_version < :v AND #version >= :v"),
		ExpressionAttributeNames: map[string]string{"#version": "version"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":v": number(version),
		},
	})
	var stale *types.ConditionalCheckFailedException
	if errors.As(err, &stale) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("ack settings: %w", err)
	}
	return nil
}

func key(deviceID string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"device_id": &types.AttributeValueMemberS{Value: deviceID}}
}

func number(n int64) types.AttributeValue {
	return &types.AttributeValueMemberN{Value: strconv.FormatInt(n, 10)}
}

func decode(item map[string]types.AttributeValue) (Record, error) {
	var r Record
	if err := attributevalue.UnmarshalMap(item, &r); err != nil {
		return Record{}, fmt.Errorf("decode settings: %w", err)
	}
	return r, nil
}
