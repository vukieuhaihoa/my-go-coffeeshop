// Package config provides configuration management for the product service.
package config

import (
	"fmt"

	"github.com/ilyakaznacheev/cleanenv"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/configs"
)

// Config holds the configuration for the product service.
type Config struct {
	configs.App  `yaml:"app"`
	configs.GRPC `yaml:"grpc"`
	configs.Log  `yaml:"logger"`
}

// NewConfig reads the configuration from the specified path and returns a Config instance.
// It uses the cleanenv package to read the configuration from a YAML file and environment variables.
// If there is an error reading the configuration, it returns an error.
// Parameters:
//   - path: The path to the configuration file.
//
// Returns:
//   - A pointer to a Config instance.
//   - An error if the configuration could not be read.
func NewConfig(path string) (*Config, error) {
	cfg := &Config{}

	if err := cleanenv.ReadConfig(path, cfg); err != nil {
		return nil, fmt.Errorf("config error: %w", err)
	}

	return cfg, nil
}
