package handler

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"path"
	"slices"
	"strings"

	"miso/internal/module"
	"miso/internal/provider"
	"miso/internal/storage"

	"github.com/blang/semver/v4"
	"github.com/labstack/echo/v4"
)

// Only exact release markers count. A prefix can also contain staged uploads.
func releaseVersions(keys []string, prefix, marker string) []string {
	parsed := make(map[string]semver.Version)
	for _, key := range keys {
		rel, ok := strings.CutPrefix(key, prefix)
		if !ok {
			continue
		}
		raw, file, ok := strings.Cut(rel, "/")
		if !ok || file != marker {
			continue
		}
		if version, err := semver.Parse(raw); err == nil {
			parsed[raw] = version
		}
	}
	versions := slices.Collect(maps.Keys(parsed))
	slices.SortFunc(versions, func(a, b string) int {
		if cmp := parsed[a].Compare(parsed[b]); cmp != 0 {
			return cmp
		}
		// Build metadata has no SemVer precedence. Break ties deterministically.
		return strings.Compare(a, b)
	})
	return versions
}

func (h *Handler) providerVersions(ctx context.Context, prefix, typ string, keys []string) ([]provider.Version, error) {
	objects := make(map[string]bool, len(keys))
	for _, key := range keys {
		objects[key] = true
	}

	var versions []provider.Version
	for _, version := range releaseVersions(keys, prefix, "metadata.json") {
		data, err := h.Storage.GetBuffer(ctx, prefix+version+"/metadata.json")
		if errors.Is(err, storage.ErrNotFound) {
			continue // The release was removed after listing.
		}
		if err != nil {
			return nil, err
		}
		var meta provider.VersionMetadata
		if json.Unmarshal(data, &meta) != nil || len(meta.Protocols) == 0 || len(meta.SigningKeys.GPGPublicKeys) == 0 {
			continue
		}

		v := provider.Version{Version: version, Protocols: meta.Protocols}
		for _, p := range meta.Platforms {
			archive, sums := providerFiles(prefix, typ, version, p.OS, p.Arch)
			if !segment.MatchString(p.OS) || !segment.MatchString(p.Arch) ||
				p.Filename != path.Base(archive) || p.Shasum == "" ||
				!objects[archive] || !objects[sums] || !objects[sums+".sig"] {
				continue
			}
			v.Platforms = append(v.Platforms, provider.Platform{OS: p.OS, Arch: p.Arch})
		}
		if len(v.Platforms) > 0 {
			versions = append(versions, v)
		}
	}
	return versions, nil
}

func (h *Handler) ListProviderVersions(c echo.Context) error {
	ctx, prefix := c.Request().Context(), providerPrefix(c)
	keys, err := h.Storage.List(ctx, prefix)
	if err != nil {
		return storageError(err)
	}
	versions, err := h.providerVersions(ctx, prefix, c.Param("type"), keys)
	if err != nil {
		return storageError(err)
	}
	if len(versions) == 0 {
		return echo.ErrNotFound
	}
	return c.JSON(http.StatusOK, provider.Metadata{Versions: versions})
}

func (h *Handler) ListModuleVersions(c echo.Context) error {
	prefix := modulePrefix(c)
	keys, err := h.Storage.List(c.Request().Context(), prefix)
	if err != nil {
		return storageError(err)
	}
	var versions []module.Version
	for _, v := range releaseVersions(keys, prefix, "module.zip") {
		versions = append(versions, module.Version{Version: v})
	}
	if len(versions) == 0 {
		return echo.ErrNotFound
	}
	return c.JSON(http.StatusOK, echo.Map{"modules": []module.Metadata{{Versions: versions}}})
}

func (h *Handler) ListCatalogProviders(c echo.Context) error {
	ctx := c.Request().Context()
	keys, err := h.Storage.List(ctx, "providers/")
	if err != nil {
		return storageError(err)
	}

	groups := make(map[string][]string)
	for _, key := range keys {
		parts := strings.SplitN(key, "/", 4)
		if len(parts) != 4 || parts[0] != "providers" || !segment.MatchString(parts[1]) || !segment.MatchString(parts[2]) {
			continue
		}
		address := parts[1] + "/" + parts[2]
		groups[address] = append(groups[address], key)
	}

	providers := make([]echo.Map, 0, len(groups))
	for _, address := range slices.Sorted(maps.Keys(groups)) {
		namespace, typ, _ := strings.Cut(address, "/")
		versions, err := h.providerVersions(ctx, "providers/"+address+"/", typ, groups[address])
		if err != nil {
			return storageError(err)
		}
		if len(versions) != 0 {
			providers = append(providers, echo.Map{"namespace": namespace, "type": typ})
		}
	}
	return c.JSON(http.StatusOK, echo.Map{"providers": providers})
}

func (h *Handler) ListCatalogModules(c echo.Context) error {
	keys, err := h.Storage.List(c.Request().Context(), "modules/")
	if err != nil {
		return storageError(err)
	}
	entries := make(map[string]echo.Map)
	for _, key := range keys {
		parts := strings.Split(key, "/")
		if len(parts) != 6 || parts[0] != "modules" || parts[5] != "module.zip" ||
			!segment.MatchString(parts[1]) || !segment.MatchString(parts[2]) || !segment.MatchString(parts[3]) {
			continue
		}
		if _, err := semver.Parse(parts[4]); err != nil {
			continue
		}
		entries[strings.Join(parts[1:4], "/")] = echo.Map{"namespace": parts[1], "name": parts[2], "provider": parts[3]}
	}
	modules := make([]echo.Map, 0, len(entries))
	for _, address := range slices.Sorted(maps.Keys(entries)) {
		modules = append(modules, entries[address])
	}
	return c.JSON(http.StatusOK, echo.Map{"modules": modules})
}
