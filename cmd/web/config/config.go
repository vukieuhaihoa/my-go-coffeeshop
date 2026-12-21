// Package config provides the configuration structures and functions for the web service.
package config

import (
	"fmt"

	"github.com/ilyakaznacheev/cleanenv"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/configs"
)

type (
	// Config holds the configuration for the web service.
	Config struct {
		configs.App `yaml:"app"`
		HTTP        `yaml:"http"`
		Browser     `yaml:"browser"`
		configs.Log `yaml:"logger"`
	}

	// HTTP holds the HTTP server configuration.
	HTTP struct {
		Host string `yaml:"host" env:"HTTP_HOST" env-default:"0.0.0.0" env-description:"The host of the HTTP server"`
		Port string `env-required:"true" yaml:"port" env:"HTTP_PORT" env-description:"The port of the HTTP server"`
	}

	// Browser holds what the page needs to know. Addresses here are seen from the browser, not from a container.
	Browser struct {
		ProxyURL string `env-required:"true" yaml:"proxy_url" env:"PROXY_URL" env-description:"The URL of the proxy, as the browser reaches it"`
	}
)

// NewConfig reads the configuration from the specified path and returns a Config instance.
// Environment variables override the values in the file.
func NewConfig(path string) (*Config, error) {
	cfg := &Config{}

	if err := cleanenv.ReadConfig(path, cfg); err != nil {
		return nil, fmt.Errorf("config error: %w", err)
	}

	return cfg, nil
}
