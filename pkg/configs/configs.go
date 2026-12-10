// Package configs holds the configuration blocks that several services share.
// Each service embeds the blocks it needs in its own Config.
package configs

type (
	// App names the running service.
	App struct {
		Name    string `env-required:"true" yaml:"name" env:"APP_NAME" env-description:"The name of the application"`
		Version string `env-required:"true" yaml:"version" env:"APP_VERSION" env-description:"The version of the application"`
	}

	// GRPC is where a gRPC server listens.
	GRPC struct {
		Host string `yaml:"host" env:"GRPC_HOST" env-default:"0.0.0.0" env-description:"The host of the gRPC server"`
		Port string `env-required:"true" yaml:"port" env:"GRPC_PORT" env-description:"The port of the gRPC server"`
	}

	// Log configures the logger.
	Log struct {
		Level string `yaml:"log_level" env:"LOG_LEVEL" env-default:"debug" env-description:"The log level of the application"`
	}

	// RabbitMQ is how to reach the message broker and which exchange carries the orders.
	RabbitMQ struct {
		URL             string `env-required:"true" yaml:"url" env:"RABBITMQ_URL" env-description:"The AMQP URL of RabbitMQ"`
		Exchange        string `yaml:"exchange" env:"RABBITMQ_EXCHANGE" env-default:"orders" env-description:"The topic exchange for order messages"`
		ConnectAttempts int    `yaml:"connect_attempts" env:"RABBITMQ_CONNECT_ATTEMPTS" env-default:"10" env-description:"How many times to try connecting before giving up"`
	}

	// Postgres is how to reach the database.
	// Keep the password out of URL: the driver reads it from the PGPASSWORD environment variable.
	Postgres struct {
		URL          string `env-required:"true" yaml:"url" env:"DATABASE_URL" env-description:"The URL of the PostgreSQL database"`
		MaxOpenConns int    `yaml:"max_open_conns" env:"DATABASE_MAX_OPEN_CONNS" env-default:"10" env-description:"The most connections the pool opens at the same time"`
	}
)
