package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"miso/internal/config"

	"github.com/stretchr/testify/require"
)

func TestLoadCredentials(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("app:\n  secret: from-file\n"), 0o600))
	t.Setenv("APP_SECRET", "reader")
	t.Setenv("APP_PUBLISH_SECRET", "publisher")
	cfg, err := config.LoadConfig(dir)
	require.NoError(t, err)
	require.Equal(t, "reader", cfg.App.Secret)
	require.Equal(t, "publisher", cfg.App.PublishSecret)

	t.Setenv("APP_PUBLISH_SECRET", "")
	cfg, err = config.LoadConfig(dir)
	require.NoError(t, err)
	require.Empty(t, cfg.App.PublishSecret)
}
