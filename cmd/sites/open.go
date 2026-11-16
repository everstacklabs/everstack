package sites

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	hostingv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/hosting/v1"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var openSiteBrowser = defaultOpenSiteBrowser

var siteOutputIsTerminal = func(output io.Writer) bool {
	file, ok := output.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}

func newOpenCmd() *cobra.Command {
	var printURL bool
	cmd := &cobra.Command{
		Use:     "open [name]",
		Short:   "Open a site in your browser",
		Long:    "Open a hosted static site's current URL, or print it when browser access is unavailable.",
		Example: "  evs sites open docs\n  evs sites open\n  evs sites open docs --print",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name, err := siteNameArgument(args)
			if err != nil {
				return err
			}
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			response, err := factory.Sites().GetSite(cmd.Context(), connect.NewRequest(&hostingv1.GetSiteRequest{Slug: name}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			target := response.Msg.GetSite().GetUrl()
			if err := validateSiteURL(target); err != nil {
				return err
			}
			if printURL || !siteOutputIsTerminal(cmd.OutOrStdout()) {
				fmt.Fprintln(cmd.OutOrStdout(), target)
				return nil
			}
			if err := openSiteBrowser(target); err != nil {
				fmt.Fprintln(cmd.OutOrStdout(), target)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&printURL, "print", false, "print the site URL without opening a browser")
	return cmd
}

func validateSiteURL(target string) error {
	parsed, err := url.Parse(target)
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("refusing to open unsafe site URL %q", target)
	}
	scheme := strings.ToLower(parsed.Scheme)
	hostname := strings.ToLower(parsed.Hostname())
	if scheme == "https" || (scheme == "http" && (hostname == "localhost" || hostname == "127.0.0.1")) {
		return nil
	}
	return fmt.Errorf("refusing to open unsafe site URL %q", target)
}

func defaultOpenSiteBrowser(target string) error {
	var command string
	var args []string
	switch runtime.GOOS {
	case "darwin":
		command = "open"
		args = []string{target}
	case "linux":
		command = "xdg-open"
		args = []string{target}
	case "windows":
		// Not "cmd /c start": cmd.exe treats & | ^ in the URL as operators.
		command = "rundll32"
		args = []string{"url.dll,FileProtocolHandler", target}
	default:
		return fmt.Errorf("unsupported platform %q", runtime.GOOS)
	}
	return exec.Command(command, args...).Start()
}
