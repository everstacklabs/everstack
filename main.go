package main

import (
	"errors"
	"os"

	"github.com/everstacklabs/everstack/cmd"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
)

func main() {
	args := os.Args[1:]
	rootCmd := cmd.New(os.Stdout, os.Stdin, args, nil)
	if failed, err := rootCmd.ExecuteC(); err != nil {
		var exitCode *cmdutil.ExitCodeError
		if errors.As(err, &exitCode) {
			os.Exit(exitCode.Code)
		}
		cmd.ReportError(os.Stderr, failed, err)
		os.Exit(1)
	}
}
