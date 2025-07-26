package serve

import (
	"context"
	"fmt"

	"github.com/common-nighthawk/go-figure"
	"github.com/everstacklabs/everstack/cmd/build"
	"github.com/everstacklabs/everstack/cmd/config/gateway"
	"github.com/fatih/color"
)

func showCliInformation(startConfig *gateway.Config) {
	fmt.Printf("================================================================\n\n")
	fmt.Println(color.BlueString(figure.NewFigure("EVERSTACK", "", true).String()))
	http := "http"
	if startConfig.Server.TLS.Enabled || startConfig.Server.Config.ExternalSecure {
		http = "https"
	}
	// consoleURL := fmt.Sprintf("%s://%s:%v/ui/console\n", http, startConfig.ExternalDomain, startConfig.ExternalPort)
	healthCheckURL := fmt.Sprintf("%s://%s:%v/debug/healthz\n", http, startConfig.Server.Config.ExternalDomain, startConfig.Server.Config.ExternalPort)
	// machineIdMethod := id.MachineIdentificationMethod()
	insecure := !startConfig.Server.TLS.Enabled && !startConfig.Server.Config.ExternalSecure

	fmt.Printf("================================================================\n\n")
	fmt.Printf(" Version          	: %s\n", build.Version())
	fmt.Printf(" TLS enabled      	: %v\n", startConfig.Server.TLS.Enabled)
	fmt.Printf(" External Secure 	: %v\n", startConfig.Server.Config.ExternalSecure)
	// fmt.Printf(" Machine Id Method	: %v\n", machineIdMethod)
	// fmt.Printf(" Console URL      	: %s", color.BlueString(consoleURL))
	fmt.Printf(" Health Check URL 	: %s", color.BlueString(healthCheckURL))
	if insecure {
		fmt.Printf("\n %s: you're using plain http without TLS. Be aware this is \n", color.RedString("Warning"))
		fmt.Printf(" not a secure setup and should only be used for test systems.         \n")
		fmt.Printf(" Visit: %s    \n", color.CyanString("https://everstack.ai/docs/self-hosting/manage/tls_modes"))
	}
	fmt.Printf("\n===============================================================\n\n")
}
