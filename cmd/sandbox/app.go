package sandbox

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/spf13/cobra"
)

func newAppCmd() *cobra.Command {
	group := &cobra.Command{Use: "app", Short: "Manage a public HTTP app in a sandbox"}
	var port int
	var public, keepRunning bool
	var healthPath string
	for _, spec := range []struct{ verb, method, description string }{
		{"deploy", http.MethodPost, "Publish a running HTTP listener after it passes readiness"},
		{"status", http.MethodGet, "Show the app URL and deployment state"},
		{"unpublish", http.MethodDelete, "Remove public access and restore normal idle behavior"},
	} {
		cmd := &cobra.Command{Use: spec.verb + " <sandbox-id>", Short: spec.description, Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
				return errors.New("invalid sandbox ID")
			}
			var body any
			if spec.method == http.MethodPost {
				if !public {
					return errors.New("pass --public to make this app accessible to anyone")
				}
				if port < 1024 || port > 65535 || port == 8080 {
					return errors.New("choose a guest port between 1024 and 65535 except 8080")
				}
				body = map[string]any{"port": port, "public": true, "health_path": healthPath, "keep_running": keepRunning}
			}
			client := newClient(cmd)
			var out map[string]any
			_, err := client.doJSON(spec.method, "/v1/sandbox/instances/"+url.PathEscape(id)+"/app", nil, body, &out)
			if err != nil {
				return err
			}
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			if spec.method == http.MethodDelete {
				fmt.Fprintln(cmd.OutOrStdout(), "Unpublished. The sandbox and its processes are unchanged.")
			} else if out["published"] == true {
				fmt.Fprintf(cmd.OutOrStdout(), "%s (port %v, revision %v)\n", out["url"], out["port"], out["revision"])
				if healthy, checked := out["healthy"].(bool); checked {
					fmt.Fprintf(cmd.OutOrStdout(), "Healthy: %t\n", healthy)
				}
				if out["keep_running"] == true {
					fmt.Fprintln(cmd.OutOrStdout(), "Idle sleep is suspended while published. Running compute is billed.")
				} else {
					fmt.Fprintln(cmd.OutOrStdout(), "Sandbox idle settings still apply.")
				}
			} else {
				fmt.Fprintln(cmd.OutOrStdout(), "No published app.")
			}
			return nil
		}}
		if spec.method == http.MethodPost {
			cmd.Example = "  evs sandbox app deploy sbx_example --public --port 3000 --health-path /ready --keep-running"
			cmd.Flags().BoolVar(&public, "public", false, "allow anyone to access the app")
			cmd.Flags().IntVar(&port, "port", 0, "guest HTTP port")
			cmd.Flags().StringVar(&healthPath, "health-path", "/", "local GET path that must return HTTP 2xx")
			cmd.Flags().BoolVar(&keepRunning, "keep-running", false, "suspend idle sleep while published (running compute is billed)")
		}
		group.AddCommand(cmd)
	}
	group.AddCommand(newAppProcessCmd("start"), newAppProcessCmd("stop"), newAppProcessCmd("logs"))
	return group
}

// Supervision is guest-local. A transient unit survives CLI, shell and
// gateway disconnects, but never installs a service on the runner host.
func newAppProcessCmd(verb string) *cobra.Command {
	var port int
	var dir string
	cmd := &cobra.Command{Use: verb + " <sandbox-id>", Args: cobra.ExactArgs(1)}
	cmd.Flags().IntVar(&port, "port", 0, "guest HTTP port")
	switch verb {
	case "start":
		cmd.Use += " -- <command> [args...]"
		cmd.Short = "Run a supervised web process inside the guest without publishing it"
		cmd.Example = "  evs sandbox app start sbx_example --port 3000 -- npm start"
		cmd.Args = cobra.MinimumNArgs(2)
		cmd.Flags().StringVar(&dir, "work-dir", "/workspace", "absolute guest working directory")
	case "stop":
		cmd.Short = "Stop a supervised process (unpublish or switch ports first)"
	case "logs":
		cmd.Short = "Read the last 100 journal lines for a supervised process"
	}
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if port < 1024 || port > 65535 || port == 8080 {
			return errors.New("choose a guest port between 1024 and 65535 except 8080")
		}
		unit := fmt.Sprintf("evs-app-%d.service", port)
		var argv []string
		switch verb {
		case "start":
			if !path.IsAbs(dir) {
				return errors.New("--work-dir must be an absolute guest path")
			}
			argv = []string{
				"systemd-run", "--unit=" + unit, "--collect", "--uid=sandbox",
				"--property=Type=exec", "--property=Restart=always",
				"--property=RestartSec=3s", "--property=TimeoutStopSec=10s",
				"--working-directory=" + dir, fmt.Sprintf("--setenv=PORT=%d", port),
				"--", "/usr/bin/env", "--",
			}
			argv = append(argv, args[1:]...)
		case "stop":
			argv = []string{"systemctl", "stop", unit}
		case "logs":
			argv = []string{"journalctl", "--no-pager", "-n", "100", "-u", unit}
		}
		return runGuestCommand(cmd, append([]string{args[0]}, argv...), "", 20, nil)
	}
	return cmd
}
