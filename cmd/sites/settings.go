package sites

import (
	"errors"
	"fmt"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	hostingv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/hosting/v1"
	"github.com/spf13/cobra"
)

func newUpdateCmd() *cobra.Command {
	var spaFallback, noSpa, noIndex, index bool
	cmd := &cobra.Command{
		Use:     "update [name]",
		Short:   "Change a site's settings",
		Long:    "Change SPA fallback or search indexing settings for a hosted static site.",
		Example: "  evs sites update docs --spa\n  evs sites update --no-spa --index",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			spaChanged := cmd.Flags().Changed("spa") || cmd.Flags().Changed("no-spa")
			accessChanged := cmd.Flags().Changed("noindex") || cmd.Flags().Changed("index")
			if !spaChanged && !accessChanged {
				return errors.New("pass at least one of --spa, --no-spa, --noindex, or --index")
			}
			name, err := siteNameArgument(args)
			if err != nil {
				return err
			}
			request := &hostingv1.UpdateSiteRequest{Slug: name}
			if spaChanged {
				value := spaFallback
				if cmd.Flags().Changed("no-spa") {
					value = !noSpa
				}
				request.SpaFallback = &value
			}
			if accessChanged {
				value := hostingv1.SiteAccess_SITE_ACCESS_PUBLIC
				if cmd.Flags().Changed("noindex") {
					if noIndex {
						value = hostingv1.SiteAccess_SITE_ACCESS_NOINDEX
					}
				} else if !index {
					value = hostingv1.SiteAccess_SITE_ACCESS_NOINDEX
				}
				request.Access = &value
			}
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			response, err := factory.Sites().UpdateSite(cmd.Context(), connect.NewRequest(request))
			if err != nil {
				return cmdutil.MapError(err)
			}
			return printSite(cmd, response.Msg.GetSite())
		},
	}
	cmd.Flags().BoolVar(&spaFallback, "spa", false, "serve index.html for missing routes")
	cmd.Flags().BoolVar(&noSpa, "no-spa", false, "do not serve index.html for missing routes")
	cmd.Flags().BoolVar(&noIndex, "noindex", false, "ask search engines not to index the site")
	cmd.Flags().BoolVar(&index, "index", false, "allow search engines to index the site")
	cmd.MarkFlagsMutuallyExclusive("spa", "no-spa")
	cmd.MarkFlagsMutuallyExclusive("noindex", "index")
	return cmd
}

func siteNameArgument(args []string) (string, error) {
	if len(args) == 1 {
		return args[0], nil
	}
	link, err := readSiteLink()
	if err != nil {
		return "", err
	}
	if link == nil {
		return "", fmt.Errorf("pass a site name or deploy this directory first with evs sites deploy")
	}
	return link.Name, nil
}
