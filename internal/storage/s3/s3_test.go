package s3_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"miso/internal/config"
	"miso/internal/storage"
	"miso/internal/storage/s3"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type httpClient func(*http.Request) (*http.Response, error)

func (f httpClient) Do(req *http.Request) (*http.Response, error) { return f(req) }

func newStorage(client httpClient) *s3.Storage {
	return s3.New(config.S3{Bucket: "test-bucket"}, aws.Config{
		Region:     "us-east-1",
		HTTPClient: client,
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "test", SecretAccessKey: "test"}, nil
		}),
	})
}

func response(req *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status, Status: http.StatusText(status), Request: req,
		Header: http.Header{"Content-Type": []string{"application/xml"}},
		Body:   io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)),
	}
}

func TestObjectErrors(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
	}{
		{404, "NoSuchKey"}, {403, "AccessDenied"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			var methods []string
			s := newStorage(func(r *http.Request) (*http.Response, error) {
				methods = append(methods, r.Method)
				assert.Equal(t, "/module.zip", r.URL.Path)
				if r.Method == "HEAD" {
					return response(r, tc.status, ""), nil
				}
				return response(r, tc.status, "<Error><Code>"+tc.code+"</Code></Error>"), nil
			})
			stream, streamErr := s.GetStream(t.Context(), "module.zip")
			assert.Nil(t, stream)
			data, bufferErr := s.GetBuffer(t.Context(), "module.zip")
			assert.Nil(t, data)
			url, signErr := s.GetPresignedURL(t.Context(), "module.zip")
			assert.Empty(t, url)
			assert.Equal(t, []string{"GET", "GET", "HEAD"}, methods)
			for _, err := range []error{streamErr, bufferErr, signErr} {
				require.Error(t, err)
				if tc.status == 404 {
					assert.ErrorIs(t, err, storage.ErrNotFound)
				} else {
					assert.NotErrorIs(t, err, storage.ErrNotFound)
				}
			}
		})
	}
}

func TestPresignExistingObject(t *testing.T) {
	calls := 0
	s := newStorage(func(req *http.Request) (*http.Response, error) {
		calls++
		assert.Equal(t, "HEAD", req.Method)
		assert.Equal(t, "/module.zip", req.URL.Path)
		return response(req, 200, ""), nil
	})
	url, err := s.GetPresignedURL(t.Context(), "module.zip")
	require.NoError(t, err)
	assert.Contains(t, url, "/module.zip?")
	assert.Contains(t, url, "X-Amz-Signature=")
	assert.Equal(t, 1, calls)
}

func TestStreamFollowsRequestContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var streamCtx context.Context
	s := newStorage(func(req *http.Request) (*http.Response, error) {
		streamCtx = req.Context()
		return response(req, 200, "bytes"), nil
	})
	body, err := s.GetStream(ctx, "module.zip")
	require.NoError(t, err)
	require.NoError(t, streamCtx.Err())
	cancel()
	assert.ErrorIs(t, streamCtx.Err(), context.Canceled)
	require.NoError(t, body.Close())
}
