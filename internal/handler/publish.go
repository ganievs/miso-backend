package handler

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"

	"miso/internal/provider"
	"miso/internal/storage"

	"github.com/labstack/echo/v4"
)

const (
	maxArchiveSize  = 512 << 20
	maxMetadataSize = 1 << 20
)

func readMetadata(c echo.Context) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(c.Request().Body, maxMetadataSize+1))
	if len(data) > maxMetadataSize {
		return nil, echo.ErrStatusRequestEntityTooLarge
	}
	if err != nil || len(data) == 0 {
		return nil, echo.ErrBadRequest
	}
	return data, nil
}

// Validate the ZIP directory before exposing a module.zip or provider archive.
// Use a file so large provider archives don't have to fit in memory.
func (h *Handler) publishArchive(c echo.Context, key string) error {
	req := c.Request()
	if req.ContentLength > maxArchiveSize {
		return echo.ErrStatusRequestEntityTooLarge
	}
	tmp, err := os.CreateTemp("", "miso-*.zip")
	if err != nil {
		return storageError(err)
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()

	size, err := io.Copy(tmp, io.LimitReader(req.Body, maxArchiveSize+1))
	if err != nil {
		return storageError(err)
	}
	if size > maxArchiveSize {
		return echo.ErrStatusRequestEntityTooLarge
	}
	archive, err := zip.NewReader(tmp, size)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid ZIP archive")
	}
	hasFile := false
	for _, entry := range archive.File {
		name := strings.TrimSuffix(entry.Name, "/")
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:\x00") {
			return echo.NewHTTPError(http.StatusBadRequest, "invalid ZIP entry path")
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		if !entry.Mode().IsRegular() {
			return echo.NewHTTPError(http.StatusBadRequest, "unsupported ZIP entry type")
		}
		hasFile = true
	}
	if !hasFile {
		return echo.NewHTTPError(http.StatusBadRequest, "empty ZIP archive")
	}

	if err := h.Storage.Put(req.Context(), key, io.NewSectionReader(tmp, 0, size)); err != nil {
		return storageError(err)
	}
	return c.JSON(http.StatusCreated, echo.Map{"status": "ok"})
}

func (h *Handler) PublishModuleVersion(c echo.Context) error {
	return h.publishArchive(c, modulePrefix(c)+c.Param("version")+"/module.zip")
}

func uploadKeys(c echo.Context) (string, string) {
	return providerFiles(providerPrefix(c), c.Param("type"), c.Param("version"), c.Param("os"), c.Param("arch"))
}

func (h *Handler) PublishProviderArchive(c echo.Context) error {
	key, _ := uploadKeys(c)
	return h.publishArchive(c, key)
}

func (h *Handler) PublishProviderShasums(c echo.Context) error {
	_, key := uploadKeys(c)
	return h.publishChecksumFile(c, key)
}

func (h *Handler) PublishProviderShasumsSig(c echo.Context) error {
	_, key := uploadKeys(c)
	return h.publishChecksumFile(c, key+".sig")
}

func (h *Handler) publishChecksumFile(c echo.Context, key string) error {
	data, err := readMetadata(c)
	if err != nil {
		return err
	}
	if err := h.Storage.Put(c.Request().Context(), key, bytes.NewReader(data)); err != nil {
		return storageError(err)
	}
	return c.JSON(http.StatusCreated, echo.Map{"status": "ok"})
}

func (h *Handler) PublishProviderMetadata(c echo.Context) error {
	data, err := readMetadata(c)
	if err != nil {
		return err
	}
	var req struct {
		Protocols   []string             `json:"protocols"`
		Shasum      string               `json:"shasum"`
		SigningKeys provider.SigningKeys `json:"signing_keys"`
	}
	if json.Unmarshal(data, &req) != nil || len(req.Protocols) == 0 || req.Shasum == "" || len(req.SigningKeys.GPGPublicKeys) == 0 {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid provider metadata")
	}

	ctx := c.Request().Context()
	key := providerPrefix(c) + c.Param("version") + "/metadata.json"
	var meta provider.VersionMetadata
	existing, err := h.Storage.GetBuffer(ctx, key)
	if err == nil {
		if err := json.Unmarshal(existing, &meta); err != nil {
			return echo.NewHTTPError(http.StatusInternalServerError, "corrupt metadata").SetInternal(err)
		}
	} else if !errors.Is(err, storage.ErrNotFound) {
		return storageError(err)
	}

	meta.Protocols, meta.SigningKeys = req.Protocols, req.SigningKeys
	archive, _ := uploadKeys(c)
	p := provider.PlatformArtifact{
		OS: c.Param("os"), Arch: c.Param("arch"),
		Filename: path.Base(archive), Shasum: req.Shasum,
	}
	i := slices.IndexFunc(meta.Platforms, func(other provider.PlatformArtifact) bool {
		return other.OS == p.OS && other.Arch == p.Arch
	})
	if i >= 0 {
		meta.Platforms[i] = p
	} else {
		meta.Platforms = append(meta.Platforms, p)
	}

	encoded, err := json.Marshal(meta)
	if err != nil {
		return echo.ErrInternalServerError
	}
	if err := h.Storage.Put(ctx, key, bytes.NewReader(encoded)); err != nil {
		return storageError(err)
	}
	return c.JSON(http.StatusOK, echo.Map{"status": "ok"})
}
