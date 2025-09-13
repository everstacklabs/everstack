package serve

import (
	"fmt"
	"strings"
	"time"

	"github.com/common-nighthawk/go-figure"
	"github.com/fatih/color"
	"github.com/everstacklabs/everstack/cmd/build"
	"github.com/everstacklabs/everstack/cmd/config/gateway/validator"
	"github.com/everstacklabs/everstack/internal/lib/idgenerator"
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

func MustNewConfig(v *viper.Viper, embeddedDefaults *EmbeddedDefaults) *validator.Config {
	// Get the config file path from viper
	configPath := v.ConfigFileUsed()
	if configPath == "" {
		logger.Fatal("no config file specified, use --config flag")
	}

	// Load user configuration using the new type-safe system
	userConfig, err := validator.LoadConfig(configPath)
	if err != nil {
		logger.WithFields("error", err, "config_file", configPath).Fatal("failed to load user configuration")
	}

	// Convert embedded defaults to gateway.DefaultConfigs
	defaults := &validator.DefaultConfigs{
		Server:     embeddedDefaults.Server,
		Models:     embeddedDefaults.Models,
		Providers:  embeddedDefaults.Providers,
		Guardrails: embeddedDefaults.Guardrails,
		Alerts:     embeddedDefaults.Alerts,
		Agents:     embeddedDefaults.Agents,
	}

	// Validate default configurations
	if err := validator.ValidateDefaultConfigs(defaults); err != nil {
		logger.WithFields("error", err).Fatal("default configurations validation failed")
	}

	// Load and validate server configuration with defaults
	serverConfig, err := validator.LoadServerConfig(userConfig, defaults)
	if err != nil {
		logger.WithFields("error", err).Fatal("failed to load and validate server configuration")
	}

	// Load and validate gateway configuration
	gatewayConfig, err := validator.LoadGatewayConfig(userConfig, defaults)
	if err != nil {
		logger.WithFields("error", err).Fatal("failed to load and validate gateway configuration")
	}

	config := &validator.Config{
		Server:   serverConfig,
		Gateway:  gatewayConfig,
		Features: userConfig.Features,
		Database: userConfig.Database,
		// Other components will be loaded as you implement them
	}

	// Configure logger and ID generator
	if config.Server != nil && config.Server.Log != nil {
		err = config.Server.Log.SetLogger()
		logger.OnError(err).Fatal("unable to set logger")
	}

	if config.Server != nil && config.Server.Machine != nil {
		idgenerator.Configure(config.Server.Machine)
	}

	showConfigSummary(config)

	return config
}

// showConfigSummary displays a clean CLI summary of the loaded configuration
func showConfigSummary(config *validator.Config) {
	fmt.Printf("================================================================\n\n")
	fmt.Println(color.BlueString(figure.NewFigure("EVERSTACK", "", true).String()))
	http := "http"
	if config.Server.TLS.Enabled || config.Server.Config.ExternalSecure {
		http = "https"
	}
	// Build host and port with sensible fallbacks if user didn't specify external values
	host := config.Server.Config.ExternalDomain
	if host == "" {
		host = "localhost"
	}
	port := config.Server.Config.ExternalPort
	if port == 0 {
		port = config.Server.Config.Port
		if port == 0 {
			port = 8089
		}
	}
	healthCheckURL := fmt.Sprintf("%s://%s:%v/debug/healthz\n", http, host, port)
	insecure := !config.Server.TLS.Enabled && !config.Server.Config.ExternalSecure

	fmt.Printf("═══════════════════════════════════════════════════════════════════════════════\n\n")
	fmt.Printf(" Version          \t: %s\n", build.Version())
	fmt.Printf(" TLS enabled      \t: %v\n", config.Server.TLS.Enabled)
	fmt.Printf(" External Secure \t: %v\n", config.Server.Config.ExternalSecure)
	// fmt.Printf(" Console URL     \t: %s", color.BlueString(consoleURL))
	fmt.Printf(" Health Check URL \t: %s", color.BlueString(healthCheckURL))
	if insecure {
		fmt.Printf("\n %s: you're using plain http without TLS. Be aware this is \n", color.RedString("Warning"))
		fmt.Printf(" not a secure setup and should only be used for test systems.         \n")
		fmt.Printf(" Visit: %s    \n", color.CyanString("https://everstack.ai/docs/self-hosting/manage/tls_modes"))
	}
	fmt.Printf("\n═══════════════════════════════════════════════════════════════════════════════\n\n")

	// Server Configuration Summary
	fmt.Println("🔧 Server Configuration:")
	if config.Server != nil {
		fmt.Printf("   • Port: %d\n", config.Server.Config.Port)
		fmt.Printf("   • External: %s:%d (secure: %t)\n",
			config.Server.Config.ExternalDomain,
			config.Server.Config.ExternalPort,
			config.Server.Config.ExternalSecure)
		fmt.Printf("   • Metrics: %s (port: %d)\n",
			config.Server.Metrics.Type,
			config.Server.Metrics.Port)
		fmt.Printf("   • Tracing: %s (fraction: %.2f)\n",
			config.Server.Tracing.Type,
			config.Server.Tracing.Fraction)
		fmt.Printf("   • TLS: %t\n", config.Server.TLS.Enabled)
		fmt.Printf("   • CORS: %t\n", config.Server.CORS.Enabled)
	} else {
		fmt.Println("   • Not configured")
	}
	fmt.Println()

	// Gateway Configuration Summary
	fmt.Println("🚪 Gateway Configuration:")
	if config.Gateway != nil {
		fmt.Printf("   • Models: %d configured\n", len(config.Gateway.Models))
		fmt.Printf("   • Rate Limiting: %t\n", config.Gateway.RateLimit.Enabled)
		fmt.Printf("   • Load Balancer: %t\n", config.Gateway.LoadBalancer.Enabled)
		fmt.Printf("   • Memory: %t\n", config.Gateway.Memory.Enabled)
		fmt.Printf("   • Function Calling: %t\n", config.Gateway.Capabilities.FunctionCalling.Enabled)
		fmt.Printf("   • File Processing: %t\n", config.Gateway.FileProcessing.Enabled)
		fmt.Printf("   • Plugins: %t\n", config.Gateway.Plugins.Enabled)
		fmt.Printf("   • Guardrails: %t\n", config.Gateway.Guardrails.Enabled)
		fmt.Printf("   • Agents: %t\n", config.Gateway.Agents.Enabled)

		// Show model details if any
		if len(config.Gateway.Models) > 0 {
			fmt.Println("   • Models:")
			for i, model := range config.Gateway.Models {
				fmt.Printf("     %d. %s (%s) - %d tokens\n",
					i+1,
					strings.Join(model.Model, ","),
					model.Provider,
					model.MaxTokens)
			}
		}
	} else {
		fmt.Println("   • Not configured")
	}
	fmt.Println()

	// Component Status
	fmt.Println("🔌 Component Status:")
	components := []struct {
		name    string
		config  interface{}
		enabled bool
	}{
		{"Secret Manager", config.SecretManager, config.SecretManager != nil},
		{"Database", config.Database, config.Database != nil},
		{"Cache", config.Cache, config.Cache != nil},
		{"Backup", config.Backup, config.Backup != nil},
		{"Alerts", config.Alerts, config.Alerts != nil},
		{"Features", config.Features, config.Features != nil},
	}

	for _, comp := range components {
		status := "❌ Not configured"
		if comp.enabled {
			status = "✅ Configured"
		}
		fmt.Printf("   • %s: %s\n", comp.name, status)
	}
	fmt.Println()

	// Configuration Summary
	fmt.Println("📊 Configuration Summary:")
	totalComponents := 8 // server, gateway, secret_manager, database, cache, backup, alerts, features
	configuredComponents := 0
	if config.Server != nil {
		configuredComponents++
	}
	if config.Gateway != nil {
		configuredComponents++
	}
	if config.SecretManager != nil {
		configuredComponents++
	}
	if config.Database != nil {
		configuredComponents++
	}
	if config.Cache != nil {
		configuredComponents++
	}
	if config.Backup != nil {
		configuredComponents++
	}
	if config.Alerts != nil {
		configuredComponents++
	}
	if config.Features != nil {
		configuredComponents++
	}

	fmt.Printf("   • Components configured: %d/%d\n", configuredComponents, totalComponents)
	fmt.Printf("   • Configuration completeness: %.1f%%\n", float64(configuredComponents)/float64(totalComponents)*100)

	fmt.Printf("\n═══════════════════════════════════════════════════════════════════════════════\n\n")
}

// Legacy function for backward compatibility (if needed)
func MustNewConfigLegacy(v *viper.Viper) *validator.Config {
	config := new(validator.Config)
	err := v.Unmarshal(config, viper.DecodeHook(
		(mapstructure.ComposeDecodeHookFunc(
			mapstructure.StringToTimeDurationHookFunc(),
			mapstructure.StringToTimeHookFunc(time.RFC3339),
			mapstructure.StringToSliceHookFunc(","),
			mapstructure.TextUnmarshallerHookFunc(),
		)),
	))

	logger.OnError(err).Fatal("unable to read everstack config")

	if config.Server != nil && config.Server.Log != nil {
		err = config.Server.Log.SetLogger()
		logger.OnError(err).Fatal("unable to set logger")
	}
	if config.Server != nil && config.Server.Machine != nil {
		idgenerator.Configure(config.Server.Machine)
	}

	return config
}
