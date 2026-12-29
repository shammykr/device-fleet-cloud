// Package snapshots stores camera snapshots in S3 and queues them for detection.
package snapshots

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/google/uuid"
)

// Job is the SQS message consumed by the worker. SnapshotID is the
// idempotency key that makes redelivered messages harmless.
type Job struct {
	SnapshotID string    `json:"snapshot_id"`
	DeviceID   string    `json:"device_id"`
	Bucket     string    `json:"bucket"`
	Key        string    `json:"key"`
	UploadedAt time.Time `json:"uploaded_at"`
}

type Uploader struct {
	s3       *s3.Client
	sqs      *sqs.Client
	bucket   string
	queueURL string
}

func NewUploader(ctx context.Context, s3c *s3.Client, sqsc *sqs.Client, bucket, queue string) (*Uploader, error) {
	out, err := sqsc.GetQueueUrl(ctx, &sqs.GetQueueUrlInput{QueueName: &queue})
	if err != nil {
		return nil, fmt.Errorf("find queue %s: %w", queue, err)
	}
	return &Uploader{s3: s3c, sqs: sqsc, bucket: bucket, queueURL: *out.QueueUrl}, nil
}

// Upload stores the image first, so a queued job always has an object to read.
func (u *Uploader) Upload(ctx context.Context, deviceID, contentType string, image []byte) (Job, error) {
	id := uuid.NewString()
	job := Job{
		SnapshotID: id,
		DeviceID:   deviceID,
		Bucket:     u.bucket,
		Key:        fmt.Sprintf("snapshots/%s/%s", deviceID, id),
		UploadedAt: time.Now().UTC(),
	}
	_, err := u.s3.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      &u.bucket,
		Key:         &job.Key,
		Body:        bytes.NewReader(image),
		ContentType: &contentType,
	})
	if err != nil {
		return Job{}, fmt.Errorf("store snapshot: %w", err)
	}
	body, err := json.Marshal(job)
	if err != nil {
		return Job{}, err
	}
	_, err = u.sqs.SendMessage(ctx, &sqs.SendMessageInput{
		QueueUrl:    &u.queueURL,
		MessageBody: aws.String(string(body)),
	})
	if err != nil {
		return Job{}, fmt.Errorf("queue snapshot: %w", err)
	}
	return job, nil
}
