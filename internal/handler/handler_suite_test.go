package handler_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"miso/internal/config"
	"miso/internal/handler"
	"miso/internal/storage"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newContext(e *echo.Echo, method, path string) (echo.Context, *httptest.ResponseRecorder) {
	req := httptest.NewRequest(method, path, nil)
	rec := httptest.NewRecorder()
	return e.NewContext(req, rec), rec
}

func zipBytes(t *testing.T, name string) []byte {
	t.Helper()
	var buf bytes.Buffer
	archive := zip.NewWriter(&buf)
	file, err := archive.Create(name)
	require.NoError(t, err)
	_, err = io.WriteString(file, "example")
	require.NoError(t, err)
	require.NoError(t, archive.Close())
	return buf.Bytes()
}

func TestDownloadProviderVersion(t *testing.T) {
	metaJSON := `{
		"protocols": ["5.1"],
		"platforms": [{"os":"linux","arch":"amd64","filename":"terraform-provider-my-type_1.0.0_linux_amd64.zip","shasum":"deadbeef"}],
		"signing_keys": {"gpg_public_keys": [{"key_id":"ABC","ascii_armor":"armor","trust_signature":"","source":"","source_url":""}]}
	}`

	t.Run("presigned-url full response", func(t *testing.T) {
		e := echo.New()
		c, rec := newContext(e, http.MethodGet, "/")
		c.SetPath("/v1/providers/:namespace/:type/:version/download/:os/:arch")
		c.SetParamNames("namespace", "type", "version", "os", "arch")
		c.SetParamValues("my-namespace", "my-type", "1.0.0", "linux", "amd64")

		stor := &storage.MockStorage{
			GetBufferFunc: func(_ context.Context, key string) ([]byte, error) {
				if strings.HasSuffix(key, "/metadata.json") {
					return []byte(metaJSON), nil
				}
				return nil, nil
			},
			GetPresignedURLFunc: func(_ context.Context, key string) (string, error) {
				return "https://example.com/" + key, nil
			},
		}

		cfg := config.S3{DownloadMode: "presigned-url"}
		h := handler.NewHandler(stor, cfg, "", "")

		require.NoError(t, h.DownloadProviderVersion(c))
		assert.Equal(t, http.StatusOK, rec.Code)

		var resp struct {
			Protocols           []string `json:"protocols"`
			OS                  string   `json:"os"`
			Arch                string   `json:"arch"`
			Filename            string   `json:"filename"`
			DownloadURL         string   `json:"download_url"`
			SHASumsURL          string   `json:"shasums_url"`
			SHASumsSignatureURL string   `json:"shasums_signature_url"`
			SHASum              string   `json:"shasum"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.Equal(t, []string{"5.1"}, resp.Protocols)
		assert.Equal(t, "linux", resp.OS)
		assert.Equal(t, "amd64", resp.Arch)
		assert.Equal(t, "terraform-provider-my-type_1.0.0_linux_amd64.zip", resp.Filename)
		assert.NotEmpty(t, resp.DownloadURL)
		assert.True(t, strings.HasSuffix(resp.SHASumsURL, "_SHA256SUMS"))
		assert.Equal(t, resp.SHASumsURL+".sig", resp.SHASumsSignatureURL)
		assert.Equal(t, "deadbeef", resp.SHASum)
	})

	t.Run("not found when metadata missing", func(t *testing.T) {
		e := echo.New()
		c, _ := newContext(e, http.MethodGet, "/")
		c.SetPath("/v1/providers/:namespace/:type/:version/download/:os/:arch")
		c.SetParamNames("namespace", "type", "version", "os", "arch")
		c.SetParamValues("my-namespace", "my-type", "2.0.0", "linux", "amd64")

		stor := &storage.MockStorage{}
		cfg := config.S3{DownloadMode: "presigned-url"}
		h := handler.NewHandler(stor, cfg, "", "")

		err := h.DownloadProviderVersion(c)
		var he *echo.HTTPError
		require.ErrorAs(t, err, &he)
		assert.Equal(t, http.StatusNotFound, he.Code)
	})

	t.Run("not found when platform missing", func(t *testing.T) {
		e := echo.New()
		c, _ := newContext(e, http.MethodGet, "/")
		c.SetPath("/v1/providers/:namespace/:type/:version/download/:os/:arch")
		c.SetParamNames("namespace", "type", "version", "os", "arch")
		c.SetParamValues("my-namespace", "my-type", "1.0.0", "windows", "amd64")

		stor := &storage.MockStorage{
			GetBufferFunc: func(_ context.Context, key string) ([]byte, error) {
				return []byte(metaJSON), nil
			},
		}
		cfg := config.S3{DownloadMode: "presigned-url"}
		h := handler.NewHandler(stor, cfg, "", "")

		err := h.DownloadProviderVersion(c)
		var he *echo.HTTPError
		require.ErrorAs(t, err, &he)
		assert.Equal(t, http.StatusNotFound, he.Code)
	})

	t.Run("proxy", func(t *testing.T) {
		e := echo.New()
		c, rec := newContext(e, http.MethodGet, "/")
		c.SetPath("/v1/providers/:namespace/:type/:version/download/:os/:arch")
		c.SetParamNames("namespace", "type", "version", "os", "arch")
		c.SetParamValues("my-namespace", "my-type", "1.0.0", "linux", "amd64")

		stor := &storage.MockStorage{
			GetBufferFunc: func(_ context.Context, key string) ([]byte, error) {
				return []byte(metaJSON), nil
			},
			GetStreamFunc: func(_ context.Context, key string) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader("file content")), nil
			},
		}

		cfg := config.S3{DownloadMode: "proxy"}
		h := handler.NewHandler(stor, cfg, "", "")

		require.NoError(t, h.DownloadProviderVersion(c))
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "file content", rec.Body.String())
	})
}

func TestDownloadModuleVersion(t *testing.T) {
	t.Run("presigned-url returns 204 with X-Terraform-Get", func(t *testing.T) {
		e := echo.New()
		c, rec := newContext(e, http.MethodGet, "/")
		c.SetPath("/v1/modules/:namespace/:name/:provider/:version/download")
		c.SetParamNames("namespace", "name", "provider", "version")
		c.SetParamValues("my-namespace", "my-module", "my-provider", "1.0.0")

		stor := &storage.MockStorage{
			GetPresignedURLFunc: func(_ context.Context, key string) (string, error) {
				return "https://example.com/download", nil
			},
		}

		cfg := config.S3{DownloadMode: "presigned-url"}
		h := handler.NewHandler(stor, cfg, "", "")

		require.NoError(t, h.DownloadModuleVersion(c))
		assert.Equal(t, http.StatusNoContent, rec.Code)
		assert.Equal(t, "https://example.com/download", rec.Header().Get("X-Terraform-Get"))
	})

	t.Run("not found when object missing", func(t *testing.T) {
		e := echo.New()
		c, _ := newContext(e, http.MethodGet, "/")
		c.SetPath("/v1/modules/:namespace/:name/:provider/:version/download")
		c.SetParamNames("namespace", "name", "provider", "version")
		c.SetParamValues("my-namespace", "my-module", "my-provider", "9.9.9")

		stor := &storage.MockStorage{}
		cfg := config.S3{DownloadMode: "presigned-url"}
		h := handler.NewHandler(stor, cfg, "", "")

		err := h.DownloadModuleVersion(c)
		var he *echo.HTTPError
		require.ErrorAs(t, err, &he)
		assert.Equal(t, http.StatusNotFound, he.Code)
	})

	t.Run("proxy", func(t *testing.T) {
		e := echo.New()
		c, rec := newContext(e, http.MethodGet, "/")
		c.SetPath("/v1/modules/:namespace/:name/:provider/:version/download")
		c.SetParamNames("namespace", "name", "provider", "version")
		c.SetParamValues("my-namespace", "my-module", "my-provider", "1.0.0")

		stor := &storage.MockStorage{
			GetStreamFunc: func(_ context.Context, key string) (io.ReadCloser, error) {
				return io.NopCloser(strings.NewReader("file content")), nil
			},
		}

		cfg := config.S3{DownloadMode: "proxy"}
		h := handler.NewHandler(stor, cfg, "", "")

		require.NoError(t, h.DownloadModuleVersion(c))
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "file content", rec.Body.String())
	})
}

func TestPublishModuleVersion(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		e := echo.New()
		req := httptest.NewRequest(http.MethodPut, "/", bytes.NewReader(zipBytes(t, "main.tf")))
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		c.SetPath("/v1/modules/:namespace/:name/:provider/:version")
		c.SetParamNames("namespace", "name", "provider", "version")
		c.SetParamValues("my-namespace", "my-module", "aws", "1.0.0")

		var capturedKey string
		stor := &storage.MockStorage{
			PutFunc: func(_ context.Context, key string, data io.Reader) error {
				capturedKey = key
				return nil
			},
		}
		h := handler.NewHandler(stor, config.S3{}, "", "")

		require.NoError(t, h.PublishModuleVersion(c))
		assert.Equal(t, http.StatusCreated, rec.Code)
		assert.Equal(t, "modules/my-namespace/my-module/aws/1.0.0/module.zip", capturedKey)
	})
}

func TestPublishProviderMetadata(t *testing.T) {
	t.Run("new version creates metadata", func(t *testing.T) {
		e := echo.New()
		body := `{"protocols":["5.1"],"shasum":"abc123","signing_keys":{"gpg_public_keys":[{"key_id":"ABC","ascii_armor":"armor"}]}}`
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		c.SetPath("/v1/providers/:namespace/:type/:version/:os/:arch/metadata")
		c.SetParamNames("namespace", "type", "version", "os", "arch")
		c.SetParamValues("my-namespace", "my-type", "1.0.0", "linux", "amd64")

		var written []byte
		stor := &storage.MockStorage{
			PutFunc: func(_ context.Context, key string, data io.Reader) error {
				written, _ = io.ReadAll(data)
				return nil
			},
		}
		h := handler.NewHandler(stor, config.S3{}, "", "")

		require.NoError(t, h.PublishProviderMetadata(c))
		assert.Equal(t, http.StatusOK, rec.Code)

		var meta map[string]interface{}
		require.NoError(t, json.Unmarshal(written, &meta))
		assert.Equal(t, []interface{}{"5.1"}, meta["protocols"])
		platforms := meta["platforms"].([]interface{})
		require.Len(t, platforms, 1)
		p := platforms[0].(map[string]interface{})
		assert.Equal(t, "linux", p["os"])
		assert.Equal(t, "amd64", p["arch"])
		assert.Equal(t, "abc123", p["shasum"])
	})

	t.Run("existing version appends platform", func(t *testing.T) {
		e := echo.New()
		existing := `{"protocols":["5.1"],"platforms":[{"os":"linux","arch":"amd64","filename":"foo.zip","shasum":"existing"}],"signing_keys":{"gpg_public_keys":[{"key_id":"ABC","ascii_armor":"armor"}]}}`
		body := `{"protocols":["5.1"],"shasum":"new-shasum","signing_keys":{"gpg_public_keys":[{"key_id":"ABC","ascii_armor":"armor"}]}}`
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		c.SetPath("/v1/providers/:namespace/:type/:version/:os/:arch/metadata")
		c.SetParamNames("namespace", "type", "version", "os", "arch")
		c.SetParamValues("my-namespace", "my-type", "1.0.0", "darwin", "arm64")

		var written []byte
		stor := &storage.MockStorage{
			GetBufferFunc: func(_ context.Context, key string) ([]byte, error) {
				return []byte(existing), nil
			},
			PutFunc: func(_ context.Context, key string, data io.Reader) error {
				written, _ = io.ReadAll(data)
				return nil
			},
		}
		h := handler.NewHandler(stor, config.S3{}, "", "")

		require.NoError(t, h.PublishProviderMetadata(c))
		assert.Equal(t, http.StatusOK, rec.Code)

		var meta map[string]interface{}
		require.NoError(t, json.Unmarshal(written, &meta))
		platforms := meta["platforms"].([]interface{})
		assert.Len(t, platforms, 2)
	})
}

func TestRequireAuth(t *testing.T) {
	e := echo.New()

	h := handler.NewHandler(&storage.MockStorage{}, config.S3{}, "my-secret", "publisher")
	noop := func(c echo.Context) error { return c.JSON(http.StatusOK, true) }

	t.Run("no header returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		err := h.RequireAuth(noop)(c)
		var he *echo.HTTPError
		require.ErrorAs(t, err, &he)
		assert.Equal(t, http.StatusUnauthorized, he.Code)
	})

	t.Run("wrong token returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer wrong-token")
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		err := h.RequireAuth(noop)(c)
		var he *echo.HTTPError
		require.ErrorAs(t, err, &he)
		assert.Equal(t, http.StatusUnauthorized, he.Code)
	})

	t.Run("correct token passes through", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer my-secret")
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		require.NoError(t, h.RequireAuth(noop)(c))
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("empty secret disables auth", func(t *testing.T) {
		hNoAuth := handler.NewHandler(&storage.MockStorage{}, config.S3{}, "", "")
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)

		require.NoError(t, hNoAuth.RequireAuth(noop)(c))
		assert.Equal(t, http.StatusOK, rec.Code)
	})
}

func TestProxyDownloadNotFound(t *testing.T) {
	e := echo.New()
	c, _ := newContext(e, http.MethodGet, "/")
	c.SetPath("/v1/modules/:namespace/:name/:provider/:version/download")
	c.SetParamNames("namespace", "name", "provider", "version")
	c.SetParamValues("my-namespace", "my-module", "my-provider", "1.0.0")

	stor := &storage.MockStorage{
		GetStreamFunc: func(_ context.Context, key string) (io.ReadCloser, error) {
			return nil, nil
		},
	}

	cfg := config.S3{DownloadMode: "proxy"}
	h := handler.NewHandler(stor, cfg, "", "")

	err := h.DownloadModuleVersion(c)
	var he *echo.HTTPError
	require.ErrorAs(t, err, &he)
	assert.Equal(t, http.StatusNotFound, he.Code)
}

func TestPublishProviderArchive(t *testing.T) {
	e := echo.New()
	req := httptest.NewRequest(http.MethodPut, "/", bytes.NewReader(zipBytes(t, "terraform-provider-my-type")))
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetPath("/v1/providers/:namespace/:type/:version/:os/:arch/archive")
	c.SetParamNames("namespace", "type", "version", "os", "arch")
	c.SetParamValues("my-namespace", "my-type", "1.0.0", "linux", "amd64")

	var capturedKey string
	stor := &storage.MockStorage{
		PutFunc: func(_ context.Context, key string, data io.Reader) error {
			capturedKey = key
			return nil
		},
	}
	h := handler.NewHandler(stor, config.S3{}, "", "")

	require.NoError(t, h.PublishProviderArchive(c))
	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Equal(t, "providers/my-namespace/my-type/1.0.0/linux_amd64/terraform-provider-my-type_1.0.0_linux_amd64.zip", capturedKey)
}
