// Package sites implements static site hosting commands for the Everstack CLI.
package sites

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	hostingv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/hosting/v1"
	"github.com/spf13/cobra"
)

const sitePageSize = int32(100)

type siteView struct {
	ID              string `json:"id,omitempty" yaml:"id,omitempty"`
	Name            string `json:"name" yaml:"name"`
	URL             string `json:"url" yaml:"url"`
	Status          string `json:"status" yaml:"status"`
	Access          string `json:"access" yaml:"access"`
	Version         int32  `json:"version" yaml:"version"`
	Files           int32  `json:"files" yaml:"files"`
	Bytes           int64  `json:"bytes" yaml:"bytes"`
	SPAFallback     bool   `json:"spa_fallback" yaml:"spa_fallback"`
	Claimed         bool   `json:"claimed" yaml:"claimed"`
	ExpiresAt       string `json:"expires_at,omitempty" yaml:"expires_at,omitempty"`
	LastPublishedAt string `json:"last_published_at,omitempty" yaml:"last_published_at,omitempty"`
}

type publishView struct {
	Name    string `json:"name" yaml:"name"`
	Version int32  `json:"version" yaml:"version"`
	URL     string `json:"url" yaml:"url"`
	Files   int    `json:"files" yaml:"files"`
}

type localFile struct {
	relative string
	absolute string
	data     []byte
	mimeType string
	sha256   string
}

// New creates the `evs sites` command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "sites",
		Short:   "Publish and manage static sites on Everstack",
		Long:    "A site is a versioned directory of static files hosted by Everstack at an evs.run URL.",
		Example: "  evs sites publish ./dist --name product-docs\n  evs sites list\n  evs sites get product-docs",
	}
	cmd.AddCommand(newPublishCmd(), newListCmd(), newGetCmd(), newDeleteCmd(), newCapabilitiesCmd())
	for _, sub := range cmd.Commands() {
		sub.SilenceUsage = true
		sub.SilenceErrors = true
	}
	return cmd
}

func newPublishCmd() *cobra.Command {
	var name string
	var spaFallback, noIndex, includeSecrets bool
	cmd := &cobra.Command{
		Use:     "publish <dir>",
		Short:   "Publish a directory as a static site",
		Long:    "A site publish inventories local files, uploads each presigned object, and finalizes a new Everstack site version.",
		Example: "  evs sites publish ./dist\n  evs sites publish ./public --name docs --spa\n  evs sites publish ./dist --name private-preview --noindex",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			files, secrets, err := collectFiles(args[0])
			if err != nil {
				return err
			}
			if len(secrets) > 0 && !includeSecrets {
				return fmt.Errorf("refusing to publish files that look like secrets: %s; remove them or pass --include-secrets", strings.Join(secrets, ", "))
			}
			if len(files) == 0 {
				return errors.New("no publishable files found in the directory")
			}
			manifest := make([]*hostingv1.FileManifestEntry, 0, len(files))
			byPath := make(map[string]localFile, len(files))
			for _, file := range files {
				manifest = append(manifest, &hostingv1.FileManifestEntry{Path: file.relative, SizeBytes: int64(len(file.data)), ContentType: file.mimeType, Sha256: file.sha256})
				byPath[file.relative] = file
			}
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			access := hostingv1.SiteAccess_SITE_ACCESS_PUBLIC
			if noIndex {
				access = hostingv1.SiteAccess_SITE_ACCESS_NOINDEX
			}
			started, err := factory.Sites().PublishSite(cmd.Context(), connect.NewRequest(&hostingv1.PublishSiteRequest{Slug: name, Files: manifest, SpaFallback: spaFallback, Access: access}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			for _, upload := range started.Msg.GetUploads() {
				file, ok := byPath[upload.GetPath()]
				if !ok {
					return fmt.Errorf("server requested an unknown file %q", upload.GetPath())
				}
				if err := uploadFile(cmd, upload, file); err != nil {
					return err
				}
			}
			finished, err := factory.Sites().FinalizeSite(cmd.Context(), connect.NewRequest(&hostingv1.FinalizeSiteRequest{Slug: started.Msg.GetSlug(), Version: started.Msg.GetVersion(), FinalizeToken: started.Msg.GetFinalizeToken()}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			out := publishView{Name: finished.Msg.GetSlug(), Version: finished.Msg.GetVersion(), URL: finished.Msg.GetUrl(), Files: len(files)}
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Published %d files to %s\n", len(files), out.URL)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "site name, generated by the server when omitted")
	cmd.Flags().BoolVar(&spaFallback, "spa", false, "serve index.html for missing routes")
	cmd.Flags().BoolVar(&noIndex, "noindex", false, "ask search engines not to index the site")
	cmd.Flags().BoolVar(&includeSecrets, "include-secrets", false, "allow files with obvious secret names")
	return cmd
}

func newListCmd() *cobra.Command {
	return &cobra.Command{Use: "list", Short: "List hosted static sites", Long: "A site listing shows static sites owned by the current Everstack organization.", Example: "  evs sites list\n  evs sites list -o json", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		factory, err := newFactory(cmd)
		if err != nil {
			return err
		}
		items := make([]siteView, 0)
		token := ""
		for {
			resp, err := factory.Sites().ListSites(cmd.Context(), connect.NewRequest(&hostingv1.ListSitesRequest{PageSize: sitePageSize, PageToken: token}))
			if err != nil {
				return cmdutil.MapError(err)
			}
			for _, item := range resp.Msg.GetSites() {
				items = append(items, view(item))
			}
			token = resp.Msg.GetNextPageToken()
			if token == "" {
				break
			}
		}
		if handled, err := cmdutil.PrintStructured(cmd, map[string]any{"sites": items}); handled || err != nil {
			return err
		}
		if len(items) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "No sites published. Publish one with `evs sites publish <dir>`.")
			return nil
		}
		printer, err := cmdutil.Printer(cmd)
		if err != nil {
			return err
		}
		rows := make([][]string, 0, len(items))
		for _, item := range items {
			rows = append(rows, []string{item.Name, item.Status, fmt.Sprint(item.Version), fmt.Sprint(item.Files), item.URL})
		}
		printer.Table([]string{"NAME", "STATUS", "VERSION", "FILES", "URL"}, rows)
		return nil
	}}
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{Use: "get <name>", Short: "Show a hosted static site", Long: "A site detail describes one static site and its current Everstack-hosted version.", Example: "  evs sites get product-docs\n  evs sites get product-docs -o yaml", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		factory, err := newFactory(cmd)
		if err != nil {
			return err
		}
		resp, err := factory.Sites().GetSite(cmd.Context(), connect.NewRequest(&hostingv1.GetSiteRequest{Slug: args[0]}))
		if err != nil {
			return cmdutil.MapError(err)
		}
		out := view(resp.Msg.GetSite())
		if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
			return err
		}
		printer, err := cmdutil.Printer(cmd)
		if err != nil {
			return err
		}
		printer.Table([]string{"NAME", "STATUS", "ACCESS", "VERSION", "FILES", "BYTES", "URL"}, [][]string{{out.Name, out.Status, out.Access, fmt.Sprint(out.Version), fmt.Sprint(out.Files), fmt.Sprint(out.Bytes), out.URL}})
		return nil
	}}
}

func newDeleteCmd() *cobra.Command {
	return &cobra.Command{Use: "delete <name>", Short: "Delete a hosted static site", Long: "Deleting a site removes every hosted version and stops serving its Everstack URL.", Example: "  evs sites delete product-docs\n  evs --yes sites delete old-preview", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if !cmdutil.Confirm(cmd, fmt.Sprintf("Delete site %q and all of its hosted content?", args[0])) {
			return errors.New("site deletion cancelled")
		}
		factory, err := newFactory(cmd)
		if err != nil {
			return err
		}
		_, err = factory.Sites().DeleteSite(cmd.Context(), connect.NewRequest(&hostingv1.DeleteSiteRequest{Slug: args[0]}))
		if err != nil {
			return cmdutil.MapError(err)
		}
		out := map[string]any{"deleted": args[0]}
		if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Deleted site %q and all of its hosted content.\n", args[0])
		return nil
	}}
}

func newCapabilitiesCmd() *cobra.Command {
	return &cobra.Command{Use: "capabilities", Short: "Show static hosting availability", Long: "Hosting capabilities describe whether this Everstack deployment can publish and serve static sites.", Example: "  evs sites capabilities\n  evs sites capabilities -o json", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		factory, err := newFactory(cmd)
		if err != nil {
			return err
		}
		resp, err := factory.Sites().GetHostingCapabilities(cmd.Context(), connect.NewRequest(&hostingv1.HostingCapabilitiesRequest{}))
		if err != nil {
			return cmdutil.MapError(err)
		}
		out := map[string]any{"hosting_enabled": resp.Msg.GetHostingEnabled(), "anonymous_publishing_enabled": resp.Msg.GetAnonymousPublishingEnabled(), "base_domain": resp.Msg.GetBaseDomain()}
		if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
			return err
		}
		printer, err := cmdutil.Printer(cmd)
		if err != nil {
			return err
		}
		printer.Table([]string{"ENABLED", "ANONYMOUS", "BASE DOMAIN"}, [][]string{{fmt.Sprint(resp.Msg.GetHostingEnabled()), fmt.Sprint(resp.Msg.GetAnonymousPublishingEnabled()), resp.Msg.GetBaseDomain()}})
		return nil
	}}
}

func view(site *hostingv1.Site) siteView {
	if site == nil {
		return siteView{}
	}
	out := siteView{ID: site.GetId(), Name: site.GetSlug(), URL: site.GetUrl(), Status: strings.ToLower(strings.TrimPrefix(site.GetStatus().String(), "SITE_STATUS_")), Access: strings.ToLower(strings.TrimPrefix(site.GetAccess().String(), "SITE_ACCESS_")), Version: site.GetCurrentVersion(), Files: site.GetFileCount(), Bytes: site.GetTotalBytes(), SPAFallback: site.GetSpaFallback(), Claimed: site.GetClaimed()}
	if site.GetExpiresAt() != nil {
		out.ExpiresAt = site.GetExpiresAt().AsTime().Format(time.RFC3339)
	}
	if site.GetLastPublishedAt() != nil {
		out.LastPublishedAt = site.GetLastPublishedAt().AsTime().Format(time.RFC3339)
	}
	return out
}

func collectFiles(root string) ([]localFile, []string, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, nil, err
	}
	if !info.IsDir() {
		return nil, nil, fmt.Errorf("%s is not a directory", root)
	}
	matcher, err := loadIgnore(root)
	if err != nil {
		return nil, nil, err
	}
	files := make([]localFile, 0)
	secrets := make([]string, 0)
	err = filepath.WalkDir(root, func(filePath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(root, filePath)
		if err != nil {
			return err
		}
		relative = filepath.ToSlash(relative)
		if relative == "." {
			return nil
		}
		if relative == ".git" || strings.HasPrefix(relative, ".git/") {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if matcher.match(relative, entry.IsDir()) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		if relative == ".gitignore" || relative == ".evsignore" {
			return nil
		}
		if secretName(path.Base(relative)) {
			secrets = append(secrets, relative)
		}
		data, err := os.ReadFile(filePath)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		mimeType := mime.TypeByExtension(strings.ToLower(filepath.Ext(relative)))
		if mimeType == "" {
			mimeType = http.DetectContentType(data)
		}
		files = append(files, localFile{relative: relative, absolute: filePath, data: data, mimeType: mimeType, sha256: hex.EncodeToString(sum[:])})
		return nil
	})
	sort.Slice(files, func(i, j int) bool { return files[i].relative < files[j].relative })
	sort.Strings(secrets)
	return files, secrets, err
}

func secretName(name string) bool {
	lower := strings.ToLower(name)
	return lower == ".env" || lower == "id_rsa" || strings.HasSuffix(lower, ".pem")
}

type ignoreMatcher struct{ rules []ignoreRule }
type ignoreRule struct {
	regex  *regexp.Regexp
	negate bool
}

func loadIgnore(root string) (ignoreMatcher, error) {
	ignorePath := filepath.Join(root, ".evsignore")
	if _, err := os.Stat(ignorePath); errors.Is(err, os.ErrNotExist) {
		ignorePath = filepath.Join(root, ".gitignore")
	}
	data, err := os.ReadFile(ignorePath)
	if errors.Is(err, os.ErrNotExist) {
		return ignoreMatcher{}, nil
	}
	if err != nil {
		return ignoreMatcher{}, err
	}
	matcher := ignoreMatcher{}
	for _, line := range strings.Split(string(data), "\n") {
		raw := strings.TrimSpace(line)
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		negate := strings.HasPrefix(raw, "!")
		raw = strings.TrimPrefix(raw, "!")
		expression := globRegex(raw)
		compiled, err := regexp.Compile(expression)
		if err != nil {
			return ignoreMatcher{}, fmt.Errorf("invalid ignore pattern %q: %w", raw, err)
		}
		matcher.rules = append(matcher.rules, ignoreRule{regex: compiled, negate: negate})
	}
	return matcher, nil
}

func (m ignoreMatcher) match(relative string, directory bool) bool {
	candidate := relative
	if directory {
		candidate += "/"
	}
	ignored := false
	for _, rule := range m.rules {
		if rule.regex.MatchString(candidate) {
			ignored = !rule.negate
		}
	}
	return ignored
}

func globRegex(pattern string) string {
	anchored := strings.HasPrefix(pattern, "/")
	pattern = strings.TrimPrefix(pattern, "/")
	directory := strings.HasSuffix(pattern, "/")
	pattern = strings.TrimSuffix(pattern, "/")
	var out strings.Builder
	if anchored || strings.Contains(pattern, "/") {
		out.WriteString("^")
	} else {
		out.WriteString("(^|.*/)")
	}
	for index := 0; index < len(pattern); index++ {
		char := pattern[index]
		if char == '*' {
			if index+1 < len(pattern) && pattern[index+1] == '*' {
				out.WriteString(".*")
				index++
			} else {
				out.WriteString("[^/]*")
			}
		} else if char == '?' {
			out.WriteString("[^/]")
		} else {
			out.WriteString(regexp.QuoteMeta(string(char)))
		}
	}
	if directory {
		out.WriteString("(/.*)?")
	}
	out.WriteString("$")
	return out.String()
}

func uploadFile(cmd *cobra.Command, upload *hostingv1.FileUpload, file localFile) error {
	req, err := http.NewRequestWithContext(cmd.Context(), http.MethodPut, upload.GetUploadUrl(), bytes.NewReader(file.data))
	if err != nil {
		return err
	}
	for key, value := range upload.GetHeaders() {
		req.Header.Set(key, value)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("upload %s: %w", file.relative, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4*1024))
		return fmt.Errorf("upload %s: server returned %s: %s", file.relative, resp.Status, strings.TrimSpace(string(body)))
	}
	return nil
}

func newFactory(cmd *cobra.Command) (*client.Factory, error) {
	factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
	return factory, err
}
