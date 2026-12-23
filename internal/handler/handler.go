package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"strings"

	"miso/internal/config"
	"miso/internal/provider"
	"miso/internal/storage"

	"github.com/labstack/echo/v4"
)

type Handler struct {
	Storage       storage.Storage
	Config        config.S3
	readSecret    string
	publishSecret string
}

func NewHandler(s storage.Storage, cfg config.S3, readSecret, publishSecret string) *Handler {
	// Never grant write access to the sample credential or a reader token.
	if publishSecret == readSecret || publishSecret == "dummy" || strings.TrimSpace(publishSecret) != publishSecret {
		publishSecret = ""
	}
	return &Handler{Storage: s, Config: cfg, readSecret: readSecret, publishSecret: publishSecret}
}

func storageError(err error) error {
	if errors.Is(err, storage.ErrNotFound) {
		return echo.ErrNotFound
	}
	return echo.NewHTTPError(http.StatusInternalServerError, "storage operation failed").SetInternal(err)
}

func providerPrefix(c echo.Context) string {
	return "providers/" + c.Param("namespace") + "/" + c.Param("type") + "/"
}

func modulePrefix(c echo.Context) string {
	return "modules/" + c.Param("namespace") + "/" + c.Param("name") + "/" + c.Param("provider") + "/"
}

func providerFiles(prefix, typ, version, os, arch string) (archive, sums string) {
	platform := os + "_" + arch
	base := "terraform-provider-" + typ + "_" + version
	dir := prefix + version + "/" + platform + "/"
	return dir + base + "_" + platform + ".zip", dir + base + "_SHA256SUMS"
}

func (h *Handler) DownloadProviderVersion(c echo.Context) error {
	ctx := c.Request().Context()
	prefix := providerPrefix(c)
	version, os, arch := c.Param("version"), c.Param("os"), c.Param("arch")
	data, err := h.Storage.GetBuffer(ctx, prefix+version+"/metadata.json")
	if err != nil {
		return storageError(err)
	}
	var meta provider.VersionMetadata
	if err := json.Unmarshal(data, &meta); err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "corrupt metadata").SetInternal(err)
	}

	var artifact *provider.PlatformArtifact
	for i, platform := range meta.Platforms {
		if platform.OS == os && platform.Arch == arch {
			artifact = &meta.Platforms[i]
			break
		}
	}
	if artifact == nil {
		return echo.ErrNotFound
	}

	zipKey, sumsKey := providerFiles(prefix, c.Param("type"), version, os, arch)
	if path.Base(zipKey) != artifact.Filename {
		return echo.NewHTTPError(http.StatusInternalServerError, "invalid provider filename")
	}
	if h.Config.DownloadMode == "proxy" {
		return h.proxyDownload(c, zipKey)
	}

	downloadURL, err := h.Storage.GetPresignedURL(ctx, zipKey)
	if err != nil {
		return storageError(err)
	}
	sumsURL, err := h.Storage.GetPresignedURL(ctx, sumsKey)
	if err != nil {
		return storageError(err)
	}
	sigURL, err := h.Storage.GetPresignedURL(ctx, sumsKey+".sig")
	if err != nil {
		return storageError(err)
	}

	return c.JSON(http.StatusOK, provider.Provider{
		Protocols: meta.Protocols, OS: os, Arch: arch, Filename: artifact.Filename,
		DownloadURL: downloadURL, SHASumsURL: sumsURL, SHASumsSignatureURL: sigURL,
		SHASum: artifact.Shasum, SigningKeys: meta.SigningKeys,
	})
}

func (h *Handler) DownloadModuleVersion(c echo.Context) error {
	key := modulePrefix(c) + c.Param("version") + "/module.zip"
	if h.Config.DownloadMode == "proxy" {
		return h.proxyDownload(c, key)
	}

	downloadURL, err := h.Storage.GetPresignedURL(c.Request().Context(), key)
	if err != nil {
		return storageError(err)
	}
	c.Response().Header().Set("X-Terraform-Get", downloadURL)
	return c.NoContent(http.StatusNoContent)
}

func (h *Handler) proxyDownload(c echo.Context, key string) error {
	stream, err := h.Storage.GetStream(c.Request().Context(), key)
	if err != nil {
		return storageError(err)
	}
	if stream == nil {
		return echo.ErrNotFound
	}
	defer func() { _ = stream.Close() }()
	return c.Stream(http.StatusOK, echo.MIMEOctetStream, stream)
}
