package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"miso/internal/config"
	"miso/internal/handler"
	"miso/internal/provider"
	"miso/internal/storage"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

func TestPublishProvider(t *testing.T) {
	const prefix = "providers/team/test/1.0.0/"
	const filename = "terraform-provider-test_1.0.0_linux_amd64.zip"
	const sums = "terraform-provider-test_1.0.0_SHA256SUMS"
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		file := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(file, data, 0o600))
		return file
	}
	var archive bytes.Buffer
	w := zip.NewWriter(&archive)
	f, err := w.Create("terraform-provider-test")
	require.NoError(t, err)
	_, err = io.WriteString(f, "test")
	require.NoError(t, err)
	require.NoError(t, w.Close())

	objects := map[string][]byte{}
	s := &storage.MockStorage{PutFunc: func(_ context.Context, key string, r io.Reader) error {
		data, err := io.ReadAll(r)
		objects[key] = data
		return err
	}}
	e := echo.New()
	handler.NewHandler(s, config.S3{}, "reader", "publisher").Register(e.Group("/v1"))
	server := httptest.NewServer(e)
	t.Setenv("MISO_REGISTRY", server.URL)
	t.Setenv("MISO_TOKEN", "publisher")
	err = newApp().Run([]string{
		"miso-cli", "provider", "publish",
		"--namespace", "team", "--type", "test", "--version", "1.0.0", "--os", "linux", "--arch", "amd64",
		"--archive", write(filename, archive.Bytes()),
		"--shasums", write(sums, []byte("abc  "+filename+"\n")),
		"--shasums-sig", write(sums+".sig", []byte("signature")),
		"--signing-key", write("keys.json", []byte(`[{"key_id":"id","ascii_armor":"key"}]`)),
	})
	server.Close()
	require.NoError(t, err)
	require.Len(t, objects, 4)
	require.Equal(t, archive.Bytes(), objects[prefix+"linux_amd64/"+filename])
	require.NotEmpty(t, objects[prefix+"linux_amd64/"+sums])
	require.NotEmpty(t, objects[prefix+"linux_amd64/"+sums+".sig"])
	var meta provider.VersionMetadata
	require.NoError(t, json.Unmarshal(objects[prefix+"metadata.json"], &meta))
	require.Len(t, meta.Platforms, 1)
	require.Equal(t, filename, meta.Platforms[0].Filename)
	require.Equal(t, "abc", meta.Platforms[0].Shasum)
}
