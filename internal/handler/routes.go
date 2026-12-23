package handler

import (
	"net/http"

	"github.com/labstack/echo/v4"
)

func (h *Handler) Register(v1 *echo.Group) {
	providers := v1.Group("/providers", h.RequireAuth, validateParams)
	providers.GET("", h.ListCatalogProviders)
	providers.GET("/:namespace/:type/versions", h.ListProviderVersions)
	providers.GET("/:namespace/:type/:version/download/:os/:arch", h.DownloadProviderVersion)
	providers.PUT("/:namespace/:type/:version/:os/:arch/archive", h.PublishProviderArchive)
	providers.POST("/:namespace/:type/:version/:os/:arch/metadata", h.PublishProviderMetadata)
	providers.PUT("/:namespace/:type/:version/:os/:arch/shasums", h.PublishProviderShasums)
	providers.PUT("/:namespace/:type/:version/:os/:arch/shasums-sig", h.PublishProviderShasumsSig)

	modules := v1.Group("/modules", h.RequireAuth, validateParams)
	modules.GET("", h.ListCatalogModules)
	modules.GET("/:namespace/:name/:provider/versions", h.ListModuleVersions)
	modules.GET("/:namespace/:name/:provider/:version/download", h.DownloadModuleVersion)
	modules.PUT("/:namespace/:name/:provider/:version", h.PublishModuleVersion)

	v1.GET("/mirror", func(c echo.Context) error {
		return c.JSON(http.StatusOK, true)
	})
}
