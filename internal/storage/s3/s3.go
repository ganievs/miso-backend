package s3

import (
	"context"
	"errors"
	"io"
	"time"

	"miso/internal/config"
	"miso/internal/storage"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

type Storage struct {
	client         *s3.Client
	presignClient  *s3.PresignClient
	bucket         string
	transferClient *transfermanager.Client
}

func New(config config.S3, sdkConfig aws.Config) *Storage {
	session := s3.NewFromConfig(sdkConfig)
	return &Storage{
		client:         session,
		presignClient:  s3.NewPresignClient(session),
		bucket:         config.Bucket,
		transferClient: transfermanager.New(session),
	}
}

// GetObject and HeadObject use different error types for a missing key.
func objectError(err error) error {
	var noKey *types.NoSuchKey
	var notFound *types.NotFound
	if errors.As(err, &noKey) || errors.As(err, &notFound) {
		return storage.ErrNotFound
	}
	return err
}

func (s *Storage) GetBuffer(ctx context.Context, key string) ([]byte, error) {
	body, err := s.GetStream(ctx, key)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	return io.ReadAll(body)
}

func (s *Storage) GetStream(ctx context.Context, key string) (io.ReadCloser, error) {
	resp, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: &s.bucket,
		Key:    aws.String(key),
	})
	if err != nil {
		return nil, objectError(err)
	}
	return resp.Body, nil
}

func (s *Storage) Put(ctx context.Context, key string, data io.Reader) error {
	_, err := s.transferClient.UploadObject(ctx, &transfermanager.UploadObjectInput{
		Bucket: &s.bucket,
		Key:    aws.String(key),
		Body:   data,
	})
	return err
}

func (s *Storage) Delete(ctx context.Context, key string) error {
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: &s.bucket,
		Key:    aws.String(key),
	})
	return err
}

func (s *Storage) List(ctx context.Context, prefix string) ([]string, error) {
	paginator := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{
		Bucket: &s.bucket,
		Prefix: aws.String(prefix),
	})

	var objects []string
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, obj := range page.Contents {
			objects = append(objects, aws.ToString(obj.Key))
		}
	}
	return objects, nil
}

func (s *Storage) GetPresignedURL(ctx context.Context, key string) (string, error) {
	// Presigning alone succeeds for nonexistent objects.
	if _, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: &s.bucket,
		Key:    aws.String(key),
	}); err != nil {
		return "", objectError(err)
	}

	result, err := s.presignClient.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: &s.bucket,
		Key:    aws.String(key),
	}, func(opts *s3.PresignOptions) {
		opts.Expires = 10 * time.Minute
	})
	if err != nil {
		return "", err
	}
	return result.URL, nil
}
