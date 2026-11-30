// Package config contains the configuration for the barista service.
package config

import (
	"time"

	"github.com/ilyakaznacheev/cleanenv"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/configs"
)

type (
	// Config holds the configuration for the barista service.
	Config struct {
		configs.App      `yaml:"app"`
		configs.RabbitMQ `yaml:"rabbitmq"`
		Barista          `yaml:"barista"`
		configs.Log      `yaml:"logger"`
	}

	// Barista configures the worker.
	Barista struct {
		Queue    string        `yaml:"queue" env:"BARISTA_QUEUE" env-default:"barista.orders" env-description:"The queue the baristas share"`
		BrewTime time.Duration `yaml:"brew_time" env:"BREW_TIME" env-default:"2s" env-description:"How long one drink takes"`
	}
)

// NewConfig reads the configuration from the specified path and returns a Config instance.
// It uses the cleanenv package to read the configuration from a YAML file and environment variables.
// If there is an error reading the configuration, it returns an error.
// Parameters:
//   - path: the path to the configuration file
//
// Returns:
//   - *Config: the configuration instance
//   - error: an error if the configuration could not be read
func NewConfig(path string) (*Config, error) {
	cfg := &Config{}

	if err := cleanenv.ReadConfig(path, cfg); err != nil {
		return nil, err
	}

	return cfg, nil
}
