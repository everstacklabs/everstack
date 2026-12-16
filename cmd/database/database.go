// Package database provides temporary local connections to managed databases.
package database

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

const loopback = "127.0.0.1"

// New creates the evs database command group.
func New() *cobra.Command {
	return newCommand(http.DefaultTransport)
}

func newCommand(transport http.RoundTripper) *cobra.Command {
	group := &cobra.Command{
		Use:     "database",
		Short:   "List and connect to managed PostgreSQL and Redis databases",
		Long:    "Use your active evs login to access managed databases on the selected instance.",
		Example: "  evs database list\n  evs database connect orders\n  evs database proxy cache --port 6380",
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "List databases in the active instance",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, catalog, err := loadCatalog(cmd.Context(), cmd, transport)
			if err != nil {
				return err
			}
			return printCatalog(cmd, catalog)
		},
	}
	connect := &cobra.Command{
		Use:   "connect <name-or-id>",
		Short: "Open an interactive psql or redis-cli session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runConnection(cmd, transport, args[0], 0, true)
		},
	}
	var port int
	proxy := &cobra.Command{
		Use:   "proxy <name-or-id>",
		Short: "Start a temporary loopback proxy for a desktop database client",
		Long:  "Listen on 127.0.0.1 and print a temporary local URL and password. Keep them private. Press Ctrl+C to stop the proxy and invalidate the password.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if port < 0 || port > 65535 {
				return errors.New("--port must be between 0 and 65535")
			}
			return runConnection(cmd, transport, args[0], port, false)
		},
	}
	proxy.Flags().IntVar(&port, "port", 0, "local TCP port (0 chooses an available port)")
	group.AddCommand(list, connect, proxy)
	return group
}

func loadCatalog(ctx context.Context, cmd *cobra.Command, transport http.RoundTripper) (*client, catalog, error) {
	c, err := newClient(cmd, transport)
	if err != nil {
		return nil, catalog{}, err
	}
	var result catalog
	err = c.request(ctx, http.MethodGet, "", &result)
	return c, result, err
}

func printCatalog(cmd *cobra.Command, result catalog) error {
	if printed, err := cmdutil.PrintStructured(cmd, result); printed {
		return err
	}
	out := cmd.OutOrStdout()
	if len(result.Services) == 0 {
		_, err := fmt.Fprintln(out, "No managed databases in this instance.")
		return err
	}
	w := tabwriter.NewWriter(out, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "NAME\tKIND\tSTATUS\tID")
	for _, s := range result.Services {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", s.Name, s.Kind, s.Status, s.ID)
	}
	if !result.CanConnect {
		fmt.Fprintln(w, "\nYour login can list databases but cannot connect to them.")
	}
	return w.Flush()
}

func runConnection(cmd *cobra.Command, transport http.RoundTripper, selector string, port int, native bool) error {
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	c, catalog, err := loadCatalog(ctx, cmd, transport)
	if err != nil {
		return err
	}
	target, err := catalog.selectService(selector)
	if err != nil {
		return err
	}
	var executable string
	if native {
		name := "psql"
		if target.Kind == "redis" {
			name = "redis-cli"
		}
		executable, err = exec.LookPath(name)
		if err != nil {
			return fmt.Errorf("install %s or run `evs database proxy %s` to use a desktop client", name, target.Name)
		}
	}
	if err := c.request(ctx, http.MethodPost, "/"+target.ID+"/probe", nil); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.ParseIP(loopback), Port: port})
	if err != nil {
		return fmt.Errorf("cannot listen on %s:%d. Choose another local port", loopback, port)
	}
	defer ln.Close()
	local := newConnection(target.Kind, ln.Addr().(*net.TCPAddr).Port)
	p := proxy{api: c, target: target, password: local.Password}
	if !native {
		if err := local.print(cmd); err != nil {
			return err
		}
		return p.serve(ctx, ln, cmd.ErrOrStderr())
	}

	// Reap the native client if the listener fails, and drain all sessions
	// before returning, even when the client fails to start.
	done := make(chan error, 1)
	go func() {
		done <- p.serve(ctx, ln, nil)
		stop()
	}()
	err = local.run(ctx, cmd, executable)
	stop()
	if serveErr := <-done; serveErr != nil {
		return serveErr
	}
	return err
}

type connection struct {
	Kind     string `json:"kind" yaml:"kind"`
	Host     string `json:"host" yaml:"host"`
	Port     int    `json:"port" yaml:"port"`
	User     string `json:"user" yaml:"user"`
	Password string `json:"password" yaml:"password"`
	Database string `json:"database" yaml:"database"`
	SSLMode  string `json:"sslmode,omitempty" yaml:"sslmode,omitempty"`
	URL      string `json:"url" yaml:"url"`
}

func newConnection(kind string, port int) connection {
	var secret [32]byte
	rand.Read(secret[:])
	c := connection{
		Kind: kind, Host: loopback, Port: port, User: "app",
		Password: hex.EncodeToString(secret[:]), Database: "0",
	}
	if kind == "postgres" {
		c.Database = "app"
		c.SSLMode = "disable"
	}
	return c
}

func (c connection) endpoint(user *url.Userinfo) string {
	u := url.URL{Scheme: c.Kind, Host: net.JoinHostPort(c.Host, strconv.Itoa(c.Port)), User: user, Path: "/" + c.Database}
	if c.SSLMode != "" {
		u.RawQuery = "sslmode=" + c.SSLMode
	}
	return u.String()
}

func (c connection) print(cmd *cobra.Command) error {
	// Only the explicit proxy command renders the temporary credential.
	c.URL = c.endpoint(url.UserPassword(c.User, c.Password))
	if printed, err := cmdutil.PrintStructured(cmd, c); printed {
		if err != nil {
			return errors.New("could not write the local database connection details")
		}
		return nil
	}
	var fields strings.Builder
	fmt.Fprintf(&fields, "URL       %s\nHost      %s\nPort      %d\nUser      %s\nPassword  %s\nDatabase  %s\n", c.URL, c.Host, c.Port, c.User, c.Password, c.Database)
	if c.SSLMode != "" {
		fmt.Fprintf(&fields, "SSL mode  %s\n", c.SSLMode)
	}
	if _, err := fmt.Fprint(cmd.OutOrStdout(), fields.String()); err != nil {
		return errors.New("could not write the local database connection details")
	}
	_, err := fmt.Fprintln(cmd.ErrOrStderr(), "Keep these temporary credentials private. Press Ctrl+C to close all connections and stop the proxy.")
	return err
}

func (c connection) run(ctx context.Context, cmd *cobra.Command, executable string) error {
	args := []string{"-X", "-w", c.endpoint(url.User(c.User))}
	auth := "PGPASSWORD=" + c.Password
	if c.Kind == "redis" {
		args = []string{"-h", c.Host, "-p", strconv.Itoa(c.Port), "--user", c.User, "-n", c.Database}
		auth = "REDISCLI_AUTH=" + c.Password
	}
	child := exec.CommandContext(ctx, executable, args...)
	child.WaitDelay = 2 * time.Second
	child.Stdin, child.Stdout, child.Stderr = cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()
	// CommandContext may kill an interactive client before its line editor
	// can restore the terminal on cancellation.
	if in, ok := child.Stdin.(*os.File); ok {
		fd := int(in.Fd())
		if state, err := term.GetState(fd); err == nil {
			defer term.Restore(fd, state)
		}
	}
	// In particular, inherited PGHOSTADDR or PGSERVICE could redirect the
	// password to a different server even with the explicit loopback URL.
	for _, key := range []string{"PATH", "HOME", "USER", "TERM", "COLORTERM", "LANG", "LC_ALL", "LC_CTYPE", "TZ", "TMPDIR", "SystemRoot", "USERPROFILE"} {
		if value, ok := os.LookupEnv(key); ok {
			child.Env = append(child.Env, key+"="+value)
		}
	}
	child.Env = append(child.Env, auth)
	if c.Kind == "postgres" {
		child.Env = append(child.Env, "PGGSSENCMODE=disable")
	}
	err := child.Run()
	if ctx.Err() != nil || err == nil {
		return nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() > 0 {
		return &cmdutil.ExitCodeError{Code: exit.ExitCode()}
	}
	return errors.New("could not run the database client")
}
