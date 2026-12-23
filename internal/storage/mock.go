package storage

import (
	"context"
	"io"
)

// MockStorage is a mock implementation of the Storage interface.
type MockStorage struct {
	ListFunc            func(ctx context.Context, prefix string) ([]string, error)
	GetPresignedURLFunc func(ctx context.Context, key string) (string, error)
	GetStreamFunc       func(ctx context.Context, key string) (io.ReadCloser, error)
	GetBufferFunc       func(ctx context.Context, key string) ([]byte, error)
	PutFunc             func(ctx context.Context, key string, data io.Reader) error
}

func (m *MockStorage) GetBuffer(ctx context.Context, key string) ([]byte, error) {
	if m.GetBufferFunc != nil {
		return m.GetBufferFunc(ctx, key)
	}
	return nil, ErrNotFound
}

func (m *MockStorage) GetStream(ctx context.Context, key string) (io.ReadCloser, error) {
	if m.GetStreamFunc != nil {
		return m.GetStreamFunc(ctx, key)
	}
	return nil, ErrNotFound
}

func (m *MockStorage) Put(ctx context.Context, key string, data io.Reader) error {
	if m.PutFunc != nil {
		return m.PutFunc(ctx, key, data)
	}
	return nil
}

func (m *MockStorage) Delete(ctx context.Context, key string) error {
	return nil
}

func (m *MockStorage) List(ctx context.Context, prefix string) ([]string, error) {
	if m.ListFunc != nil {
		return m.ListFunc(ctx, prefix)
	}
	return nil, nil
}

func (m *MockStorage) GetPresignedURL(ctx context.Context, key string) (string, error) {
	if m.GetPresignedURLFunc != nil {
		return m.GetPresignedURLFunc(ctx, key)
	}
	return "", ErrNotFound
}
