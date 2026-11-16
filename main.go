package main

import (
	"os"

	"github.com/everstacklabs/everstack/cmd"
)

func main() {
	args := os.Args[1:]
	rootCmd := cmd.New(os.Stdout, os.Stdin, args, nil)
	if failed, err := rootCmd.ExecuteC(); err != nil {
		cmd.ReportError(os.Stderr, failed, err)
		os.Exit(1)
	}
}
