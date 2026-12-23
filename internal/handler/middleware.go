package handler

import (
	"crypto/subtle"
	"net/http"
	"regexp"
	"strings"

	"github.com/blang/semver/v4"
	"github.com/labstack/echo/v4"
)

func (h *Handler) RequireAuth(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		req := c.Request()
		read := req.Method == http.MethodGet || req.Method == http.MethodHead
		if read && h.readSecret == "" {
			return next(c)
		}
		if !read && h.publishSecret == "" {
			return echo.NewHTTPError(http.StatusForbidden, "publishing is disabled")
		}

		scheme, token, ok := strings.Cut(req.Header.Get(echo.HeaderAuthorization), " ")
		if ok && strings.EqualFold(scheme, "Bearer") && token != "" {
			if subtle.ConstantTimeCompare([]byte(token), []byte(h.publishSecret)) == 1 {
				return next(c)
			}
			if subtle.ConstantTimeCompare([]byte(token), []byte(h.readSecret)) == 1 {
				if read {
					return next(c)
				}
				return echo.ErrForbidden
			}
		}

		c.Response().Header().Set("WWW-Authenticate", "Bearer")
		return echo.ErrUnauthorized
	}
}

var segment = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

func validateParams(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		for _, name := range c.ParamNames() {
			value := c.Param(name)
			if name == "version" {
				if _, err := semver.Parse(value); err != nil {
					return echo.NewHTTPError(http.StatusBadRequest, "invalid version")
				}
			} else if name != "*" && !segment.MatchString(value) {
				return echo.NewHTTPError(http.StatusBadRequest, "invalid registry address")
			}
		}
		return next(c)
	}
}
