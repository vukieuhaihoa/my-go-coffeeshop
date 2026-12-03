// Package config provides configuration management for the counter service in the my-go-coffeeshop application.
package config

import (
	"fmt"

	"github.com/ilyakaznacheev/cleanenv"

	"github.com/vukieuhaihoa/my-go-coffeeshop/pkg/configs"
)

type (

	// Config holds the configuration for the counter service.
	Config struct {
		configs.App      `yaml:"app"`
		configs.GRPC     `yaml:"grpc"`
		configs.RabbitMQ `yaml:"rabbitmq"`
		configs.Log      `yaml:"logger"`
		Upstream         `yaml:"upstream"`
		configs.Postgres `yaml:"postgres"`
	}

	// Upstream holds the addresses of the gRPC services the counter calls.
	Upstream struct {
		ProductAddr string `yaml:"product_addr" env:"PRODUCT_ADDR" env-required:"true"`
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
		return nil, fmt.Errorf("config error: %w", err)
	}

	return cfg, nil
}
