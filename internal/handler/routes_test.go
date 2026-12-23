package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"miso/internal/config"
	"miso/internal/handler"
	"miso/internal/module"
	"miso/internal/provider"
	"miso/internal/storage"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func registry(s storage.Storage, read, publish string) *echo.Echo {
	e := echo.New()
	handler.NewHandler(s, config.S3{DownloadMode: "presigned-url"}, read, publish).Register(e.Group("/v1"))
	return e
}

func request(e *echo.Echo, method, url, token string, data []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, url, bytes.NewReader(data))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, r)
	return rec
}

func TestRegistryPermissions(t *testing.T) {
	const moduleURL = "/v1/modules/team/network/aws/1.0.0"
	const providerURL = "/v1/providers/team/test/1.0.0/linux/amd64/"
	e := registry(&storage.MockStorage{}, "reader", "publisher")
	for _, token := range []string{"", "wrong"} {
		resp := request(e, "GET", "/v1/providers", token, nil)
		assert.Equal(t, 401, resp.Code)
		assert.Equal(t, "Bearer", resp.Header().Get("WWW-Authenticate"))
	}
	for _, token := range []string{"reader", "publisher"} {
		assert.Equal(t, 200, request(e, "GET", "/v1/providers", token, nil).Code)
	}
	for _, route := range []struct{ method, path string }{
		{"PUT", moduleURL},
		{"PUT", providerURL + "archive"},
		{"PUT", providerURL + "shasums"},
		{"PUT", providerURL + "shasums-sig"},
		{"POST", providerURL + "metadata"},
	} {
		assert.Equal(t, 401, request(e, route.method, route.path, "", nil).Code, route.path)
		assert.Equal(t, 403, request(e, route.method, route.path, "reader", nil).Code, route.path)
	}
	for _, secret := range []string{"", "dummy", "reader", " "} {
		disabled := registry(&storage.MockStorage{}, "reader", secret)
		assert.Equal(t, 403, request(disabled, "PUT", moduleURL, secret, nil).Code)
	}
	public := registry(&storage.MockStorage{}, "", "")
	assert.Equal(t, 200, request(public, "GET", "/v1/modules", "", nil).Code)
	assert.Equal(t, 403, request(public, "PUT", moduleURL, "", nil).Code)
}

func TestListVersions(t *testing.T) {
	const providerBase = "providers/team/test/"
	const moduleBase = "modules/team/network/aws/"
	const providerURL = "/v1/" + providerBase + "versions"
	const moduleURL = "/v1/" + moduleBase + "versions"
	want := []string{"1.9.0", "1.10.0-rc.2", "1.10.0-rc.10", "1.10.0", "2.0.0+a", "2.0.0+z"}
	objects := map[string][]byte{
		moduleBase + "3.0.0/partial.zip":               nil,
		moduleBase + "3.0.0/staged/module.zip":         nil,
		moduleBase + "01.2.3/module.zip":               nil,
		moduleBase + "v1.2.3/module.zip":               nil,
		moduleBase + "README":                          nil,
		providerBase + "3.0.0/metadata.json":           []byte("broken"),
		providerBase + "4.0.0/metadata.json":           []byte("{}"),
		providerBase + "5.0.0/linux_amd64/partial.zip": nil,
		providerBase + "1.2/metadata.json":             nil,
	}
	s := &storage.MockStorage{
		ListFunc: func(_ context.Context, prefix string) ([]string, error) {
			var keys []string
			for key := range objects {
				if strings.HasPrefix(key, prefix) {
					keys = append(keys, key, key)
				}
			}
			return keys, nil
		},
		GetBufferFunc: func(_ context.Context, key string) ([]byte, error) {
			data, ok := objects[key]
			if !ok {
				return nil, storage.ErrNotFound
			}
			return data, nil
		},
		PutFunc: func(_ context.Context, key string, r io.Reader) error {
			data, err := io.ReadAll(r)
			objects[key] = data
			return err
		},
	}
	e := registry(s, "reader", "publisher")
	for _, url := range []string{moduleURL, providerURL, "/v1/providers/other/unknown/versions", "/v1/modules/other/unknown/aws/versions"} {
		assert.Equal(t, 404, request(e, "GET", url, "reader", nil).Code, url)
	}

	archive := zipBytes(t, "example")
	meta := []byte(`{"protocols":["5.0"],"shasum":"hash","signing_keys":{"gpg_public_keys":[{"key_id":"id","ascii_armor":"key"}]}}`)
	for _, v := range want {
		base := "/v1/" + providerBase + v + "/linux/amd64/"
		require.Equal(t, 201, request(e, "PUT", "/v1/"+moduleBase+v, "publisher", archive).Code)
		require.Equal(t, 201, request(e, "PUT", base+"archive", "publisher", archive).Code)
		require.Equal(t, 201, request(e, "PUT", base+"shasums", "publisher", []byte("checksums")).Code)
		require.Equal(t, 201, request(e, "PUT", base+"shasums-sig", "publisher", []byte("signature")).Code)
		require.Equal(t, 200, request(e, "POST", base+"metadata", "publisher", meta).Code)
	}
	// A complete manifest on its own must not make an unfinished platform visible.
	objects[providerBase+"6.0.0/metadata.json"] = bytes.ReplaceAll(objects[providerBase+"1.9.0/metadata.json"], []byte("1.9.0"), []byte("6.0.0"))
	rec := request(e, "GET", providerURL, "reader", nil)
	require.Equal(t, 200, rec.Code)
	var providers provider.Metadata
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &providers))
	var got []string
	for _, v := range providers.Versions {
		got = append(got, v.Version)
		assert.Equal(t, []string{"5.0"}, v.Protocols)
		assert.Equal(t, []provider.Platform{{OS: "linux", Arch: "amd64"}}, v.Platforms)
	}
	assert.Equal(t, want, got)

	rec = request(e, "GET", moduleURL, "reader", nil)
	require.Equal(t, 200, rec.Code)
	var modules struct {
		Modules []module.Metadata `json:"modules"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &modules))
	require.Len(t, modules.Modules, 1)
	got = nil
	for _, v := range modules.Modules[0].Versions {
		got = append(got, v.Version)
	}
	assert.Equal(t, want, got)
	assert.JSONEq(t, `{"providers":[{"namespace":"team","type":"test"}]}`, request(e, "GET", "/v1/providers", "reader", nil).Body.String())
	assert.JSONEq(t, `{"modules":[{"namespace":"team","name":"network","provider":"aws"}]}`, request(e, "GET", "/v1/modules", "reader", nil).Body.String())
}

func TestRejectInvalidUploads(t *testing.T) {
	e := registry(&storage.MockStorage{PutFunc: func(context.Context, string, io.Reader) error {
		t.Fatal("invalid upload reached storage")
		return nil
	}}, "", "publisher")
	const base = "/v1/modules/team/example/aws/"
	for _, v := range []string{"v1.0.0", "1.2", "../bad", "1.0.0%2Fbad"} {
		resp := request(e, "PUT", base+v, "publisher", zipBytes(t, "main.tf"))
		assert.Contains(t, []int{400, 404, 405}, resp.Code)
	}
	for _, data := range [][]byte{[]byte("not a zip"), zipBytes(t, "../outside"), zipBytes(t, "/absolute")} {
		assert.Equal(t, 400, request(e, "PUT", base+"1.0.0", "publisher", data).Code)
	}
	assert.Equal(t, 413, request(e, "PUT", "/v1/providers/team/test/1.0.0/linux/amd64/shasums", "publisher", make([]byte, (1<<20)+1)).Code)
}

func TestStorageFailures(t *testing.T) {
	const url = "/v1/modules/team/test/aws/1.0.0/download"
	for _, tc := range []struct {
		err    error
		status int
	}{
		{storage.ErrNotFound, 404},
		{errors.New("private S3 bucket details"), 500},
	} {
		s := &storage.MockStorage{
			GetPresignedURLFunc: func(context.Context, string) (string, error) { return "", tc.err },
			GetStreamFunc:       func(context.Context, string) (io.ReadCloser, error) { return nil, tc.err },
		}
		for _, mode := range []string{"proxy", "presigned-url"} {
			e := echo.New()
			handler.NewHandler(s, config.S3{DownloadMode: mode}, "", "").Register(e.Group("/v1"))
			resp := request(e, "GET", url, "", nil)
			assert.Equal(t, tc.status, resp.Code)
			assert.Empty(t, resp.Header().Get("X-Terraform-Get"))
			assert.NotContains(t, resp.Body.String(), "private S3")
		}
	}
}
