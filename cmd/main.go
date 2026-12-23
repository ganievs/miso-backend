package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"time"

	"miso/internal/config"
	"miso/internal/handler"
	"miso/internal/storage/s3"

	awsConfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/labstack/echo-contrib/echoprometheus"
	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
)

type Services struct {
	Modules   string `json:"modules.v1"`
	Providers string `json:"providers.v1"`
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	config, err := config.LoadConfig()
	if err != nil {
		logger.Error("Could not load config", "error", err)
		os.Exit(1)
	}

	sdkConfig, err := awsConfig.LoadDefaultConfig(context.TODO())
	if err != nil {
		logger.Error("Could not load AWS configuration", "error", err)
		os.Exit(1)
	}
	storage := s3.New(config.S3, sdkConfig)

	requestLoggerConfig := middleware.RequestLoggerConfig{
		LogStatus:   true,
		LogURI:      true,
		LogError:    true,
		HandleError: true, // forwards error to the global error handler, so it can decide appropriate status code
		LogValuesFunc: func(c echo.Context, v middleware.RequestLoggerValues) error {
			if v.Error == nil {
				logger.LogAttrs(
					context.Background(), slog.LevelInfo, "REQUEST",
					slog.String("uri", v.URI),
					slog.Int("status", v.Status),
				)
			} else {
				logger.LogAttrs(
					context.Background(), slog.LevelError, "REQUEST_ERROR",
					slog.String("uri", v.URI),
					slog.Int("status", v.Status),
					slog.String("err", v.Error.Error()),
				)
			}
			return nil
		},
	}

	// Main server
	mainServer := echo.New()
	mainServer.HideBanner = true
	mainServer.Use(middleware.CORSWithConfig(middleware.CORSConfig{
		AllowOrigins: []string{"*"},
		AllowHeaders: []string{echo.HeaderOrigin, echo.HeaderContentType, echo.HeaderAccept, echo.HeaderAuthorization},
		AllowMethods: []string{echo.GET, echo.HEAD, echo.PUT, echo.PATCH, echo.POST, echo.DELETE},
	}))
	mainServer.Use(middleware.RequestLoggerWithConfig(requestLoggerConfig))
	mainServer.Use(middleware.Recover())
	mainServer.GET("/", func(c echo.Context) error {
		return c.JSON(http.StatusOK, true)
	})

	mainServer.Static("/.well-known", "public/.well-known")

	// Register v1 handler
	v1 := mainServer.Group("/v1")
	h := handler.NewHandler(storage, config.S3, config.App.Secret, config.App.PublishSecret)
	h.Register(v1)

	// Health server
	healthServer := echo.New()
	healthServer.HideBanner = true
	healthServer.Use(middleware.RequestLoggerWithConfig(requestLoggerConfig))
	healthServer.Use(middleware.Recover())
	healthServer.Use(echoprometheus.NewMiddleware("miso"))

	healthServer.GET("/health", func(c echo.Context) error {
		return c.JSON(http.StatusOK, true)
	})
	healthServer.GET("/metrics", echoprometheus.NewHandler())

	// Run all
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	go func() {
		if err := mainServer.Start(config.App.Host + ":" + config.App.Port); err != nil && err != http.ErrServerClosed {
			mainServer.Logger.Error("shutting down the server")
		}
	}()

	go func() {
		if err := healthServer.Start(config.App.Host + ":" + config.Metrics.Port); err != nil && err != http.ErrServerClosed {
			healthServer.Logger.Error("shutting down the server")
		}
	}()

	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := mainServer.Shutdown(shutdownCtx); err != nil {
		mainServer.Logger.Error(err)
	}

	if err := healthServer.Shutdown(shutdownCtx); err != nil {
		healthServer.Logger.Error(err)
	}
}
