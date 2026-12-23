package config

import (
	"github.com/spf13/viper"
)

type Config struct {
	App     App     `mapstructure:"app"`
	Metrics Metrics `mapstructure:"metrics"`
	S3      S3      `mapstructure:"s3"`
}

type App struct {
	Host          string `mapstructure:"host"`
	Port          string `mapstructure:"port"`
	Secret        string `mapstructure:"secret"`
	PublishSecret string `mapstructure:"publish_secret"`
	LogLevel      string `mapstructure:"loglevel"`
}

type Metrics struct {
	Port string `mapstructure:"port"`
}

type S3 struct {
	Bucket       string `mapstructure:"bucket"`
	DownloadMode string `mapstructure:"download_mode"`
}

func LoadConfig(paths ...string) (*Config, error) {
	v := viper.New()
	for _, path := range paths {
		v.AddConfigPath(path)
	}

	v.AddConfigPath("/app/config")
	v.AddConfigPath("./config")
	v.SetConfigName("config")
	v.SetConfigType("yaml")

	if err := v.ReadInConfig(); err != nil {
		return nil, err
	}
	if err := v.BindEnv("app.secret", "APP_SECRET"); err != nil {
		return nil, err
	}
	if err := v.BindEnv("app.publish_secret", "APP_PUBLISH_SECRET"); err != nil {
		return nil, err
	}
	var config Config
	if err := v.Unmarshal(&config); err != nil {
		return nil, err
	}

	return &config, nil
}
