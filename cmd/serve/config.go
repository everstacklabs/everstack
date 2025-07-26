package serve

import (
	"time"

	"github.com/everstacklabs/everstack/cmd/config/gateway"
	"github.com/everstacklabs/everstack/internal/lib/logger"
	"github.com/mitchellh/mapstructure"
	"github.com/spf13/viper"
)

// EmbeddedDefaults holds the embedded default configurations
type EmbeddedDefaults struct {
	Server     []byte
	Models     []byte
	Providers  []byte
	Guardrails []byte
	Alerts     []byte
	Agents     []byte
}

func MustNewConfig(v *viper.Viper, embeddedDefaults *EmbeddedDefaults) *gateway.Config {
	// Get the config file path from viper
	configPath := v.ConfigFileUsed()
	if configPath == "" {
		logger.Fatal("no config file specified, use --config flag")
	}

	if err != nil {
		logger.WithFields("error", err, "config_file", configPath).Fatal("failed to load user configuration")
	}

	// Convert embedded defaults to gateway.DefaultConfigs
	defaults := &gateway.DefaultConfigs{
		Server:     embeddedDefaults.Server,
		Models:     embeddedDefaults.Models,
		Providers:  embeddedDefaults.Providers,
		Guardrails: embeddedDefaults.Guardrails,
		Alerts:     embeddedDefaults.Alerts,
		Agents:     embeddedDefaults.Agents,
	}

	// Validate default configurations
	if err := gateway.ValidateDefaultConfigs(defaults); err != nil {
		logger.WithFields("error", err).Fatal("default configurations validation failed")
	}

	if err != nil {
		logger.WithFields("error", err).Fatal("failed to load and validate server configuration")
	}

	// Load and validate gateway configuration
	gatewayConfig, err := gateway.LoadGatewayConfig(userConfig, defaults)
	if err != nil {
		logger.WithFields("error", err).Fatal("failed to load and validate gateway configuration")
	}

	config := &gateway.Config{
		Server:  serverConfig,
		Gateway: gatewayConfig,
		// Other components will be loaded as you implement them
	}

	// Configure logger and ID generator
	// TODO: Uncomment when logger and idgenerator are implemented
	err = config.Server.Log.SetLogger()
	logger.OnError(err).Fatal("unable to set logger")
	// if err := idgenerator.Configure(config.Server.Machine); err != nil {
	// 	logger.WithFields("error", err).Fatal("failed to configure ID generator")
	// }

	logger.WithFields(
		"config_file", configPath,
		"server_port", config.Server.Config.Port,
		"tls_enabled", config.Server.TLS.Enabled,
	).Info("configuration loaded successfully with type-safe validation")

	return config
}

// Legacy function for backward compatibility (if needed)
func MustNewConfigLegacy(v *viper.Viper) *gateway.Config {
	config := new(gateway.Config)
	err := v.Unmarshal(config, viper.DecodeHook(
		(mapstructure.ComposeDecodeHookFunc(
			mapstructure.StringToTimeDurationHookFunc(),
			mapstructure.StringToTimeHookFunc(time.RFC3339),
			mapstructure.StringToSliceHookFunc(","),
			mapstructure.TextUnmarshallerHookFunc(),
		)),
	))

	logger.OnError(err).Fatal("unable to read everstack config")

	// TODO: Uncomment when logger and idgenerator are implemented
	if config.Server != nil && config.Server.Log != nil {
		err = config.Server.Log.SetLogger()
		logger.OnError(err).Fatal("unable to set logger")
	}
	// if config.Server != nil && config.Server.Machine != nil {
	// 	idgenerator.Configure(config.Server.Machine)
	// }

	return config
}
