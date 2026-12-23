package storage

import (
	"context"
	"errors"
	"io"
)

// ErrNotFound indicates that an object is missing, not that storage is unavailable.
var ErrNotFound = errors.New("object not found")

type Storage interface {
	GetBuffer(ctx context.Context, key string) ([]byte, error)
	GetStream(ctx context.Context, key string) (io.ReadCloser, error)
	Put(ctx context.Context, key string, data io.Reader) error
	Delete(ctx context.Context, key string) error
	List(ctx context.Context, prefix string) ([]string, error)
	// GetPresignedURL checks existence before signing the request.
	GetPresignedURL(ctx context.Context, key string) (string, error)
}
