// Package sites implements static site hosting commands for the Everstack CLI.
package sites

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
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
	"golang.org/x/sync/errgroup"
)

const sitePageSize = int32(100)

const (
	maxSiteFileBytes  = int64(100 << 20)
	maxSiteTotalBytes = int64(250 << 20)
	maxSiteFiles      = 2000
	uploadBaseTimeout = 30 * time.Second
)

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
	size     int64
	mimeType string
	sha256   string
}

// New creates the `evs sites` command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "sites",
		Short:   "Publish and manage static sites on Everstack",
		Long:    "A site is a versioned directory of static files hosted by Everstack at an evs.run URL.",
		Example: "  evs sites deploy ./dist --name product-docs\n  evs sites list\n  evs sites get product-docs",
	}
	cmd.AddCommand(newDeployCmd(), newListCmd(), newGetCmd(), newUpdateCmd(), newOpenCmd(), newVersionsCmd(), newChangeVersionCmd(false), newChangeVersionCmd(true), newDeleteCmd(), newCapabilitiesCmd())
	for _, sub := range cmd.Commands() {
		sub.SilenceUsage = true
		sub.SilenceErrors = true
	}
	return cmd
}

func newDeployCmd() *cobra.Command {
	var name string
	var spaFallback, noSpa, noIndex, index, newSite, includeSecrets, followSymlinks bool
	cmd := &cobra.Command{
		Use:     "deploy [dir]",
		Aliases: []string{"publish"},
		Short:   "Deploy a directory as a static site",
		Long:    "A site deploy inventories local files, uploads each presigned object, and finalizes a new Everstack site version. The first successful deploy links the current directory so later deploys can omit the site name and directory. Only root .gitignore and .evsignore files are read, with .evsignore rules applied last.",
		Example: "  evs sites deploy ./dist\n  evs sites deploy\n  evs sites deploy ./public --name docs --spa\n  evs sites deploy --new",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			link, err := readSiteLink()
			if err != nil {
				return err
			}
			directory := ""
			if len(args) == 1 {
				directory = args[0]
			} else if link != nil {
				directory = filepath.FromSlash(link.Dir)
				// A link file can come from a cloned repository, so the
				// directory it names must stay inside this project, even
				// through symlinks. An explicit argument is the user's choice.
				inside, err := insideWorkingDirectory(directory)
				if err != nil {
					return fmt.Errorf("%s names directory %q: %w", siteLinkPath, link.Dir, err)
				}
				if !inside {
					return fmt.Errorf("%s names directory %q, which is outside this project; pass the directory to deploy explicitly", siteLinkPath, link.Dir)
				}
			}
			if directory == "" {
				return errors.New("pass the directory to deploy, for example: evs sites deploy ./dist")
			}

			targetName := name
			linkedName := false
			if targetName == "" && link != nil && !newSite {
				targetName = link.Name
				linkedName = true
				fmt.Fprintf(cmd.ErrOrStderr(), "Deploying %s to %s (linked in %s)\n", directory, targetName, siteLinkPath)
			}

			files, secrets, skippedSymlinks, err := collectFiles(directory, followSymlinks)
			if err != nil {
				return err
			}
			for _, skipped := range skippedSymlinks {
				fmt.Fprintf(cmd.ErrOrStderr(), "Warning: skipped symlink %s\n", skipped)
			}
			if len(secrets) > 0 && !includeSecrets {
				return secretFilesError(secrets)
			}
			if len(files) == 0 {
				return errors.New("no publishable files found in the directory")
			}
			stage, err := os.MkdirTemp("", "evs-sites-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(stage)
			if err := stageFiles(cmd.Context(), stage, files); err != nil {
				return err
			}
			manifest := make([]*hostingv1.FileManifestEntry, 0, len(files))
			byPath := make(map[string]localFile, len(files))
			for _, file := range files {
				manifest = append(manifest, &hostingv1.FileManifestEntry{Path: file.relative, SizeBytes: file.size, ContentType: file.mimeType, Sha256: file.sha256})
				byPath[file.relative] = file
			}
			factory, err := newFactory(cmd)
			if err != nil {
				return err
			}
			existing, err := existingSite(cmd, factory, targetName)
			if err != nil {
				return err
			}
			if existing != nil {
				if !cmd.Flags().Changed("spa") && !cmd.Flags().Changed("no-spa") {
					spaFallback = existing.GetSpaFallback()
				}
				if !cmd.Flags().Changed("noindex") && !cmd.Flags().Changed("index") {
					noIndex = existing.GetAccess() == hostingv1.SiteAccess_SITE_ACCESS_NOINDEX
				}
			}
			if cmd.Flags().Changed("no-spa") {
				spaFallback = !noSpa
			}
			if cmd.Flags().Changed("index") {
				noIndex = !index
			}
			access := hostingv1.SiteAccess_SITE_ACCESS_PUBLIC
			if noIndex {
				access = hostingv1.SiteAccess_SITE_ACCESS_NOINDEX
			}
			progress := cmdutil.StartProgress(cmd, "Preparing site deployment")
			defer progress.Stop()
			started, err := factory.Sites().PublishSite(cmd.Context(), connect.NewRequest(&hostingv1.PublishSiteRequest{Slug: targetName, Files: manifest, SpaFallback: spaFallback, Access: access}))
			if err != nil {
				if linkedName && linkedSiteUnavailable(err) {
					return fmt.Errorf("the linked site %s is not available to this organization; run `evs sites deploy --new` to deploy as a new site", targetName)
				}
				if targetName != "" && connect.CodeOf(err) == connect.CodeAlreadyExists {
					return fmt.Errorf("the site name %s is already taken; choose another --name, or leave it out to get a generated name", targetName)
				}
				return cmdutil.MapError(err)
			}
			progress.Update(fmt.Sprintf("Uploading site (%d files)", len(files)))
			if err := uploadSite(cmd.Context(), started.Msg.GetUploads(), byPath); err != nil {
				return publishFailure(err, started.Msg.GetVersion())
			}
			progress.Update("Publishing site")
			finished, err := factory.Sites().FinalizeSite(cmd.Context(), connect.NewRequest(&hostingv1.FinalizeSiteRequest{Slug: started.Msg.GetSlug(), Version: started.Msg.GetVersion(), FinalizeToken: started.Msg.GetFinalizeToken()}))
			if err != nil {
				return publishFailure(cmdutil.MapError(err), started.Msg.GetVersion())
			}
			progress.Stop()
			out := publishView{Name: finished.Msg.GetSlug(), Version: finished.Msg.GetVersion(), URL: finished.Msg.GetUrl(), Files: len(files)}
			// The site is live at this point. A link that cannot be written is
			// a warning, never a failure: a CI job on a read-only checkout must
			// still get the URL, and a retry would only add another version.
			updateSiteLink(cmd, link, out.Name, directory, newSite)
			if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Deployed %d files to %s\n", len(files), out.URL)
			cmdutil.Next(cmd, "sites", "get", out.Name)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "site name, generated by the server when omitted")
	cmd.Flags().BoolVar(&spaFallback, "spa", false, "serve index.html for missing routes")
	cmd.Flags().BoolVar(&noSpa, "no-spa", false, "do not serve index.html for missing routes")
	cmd.Flags().BoolVar(&noIndex, "noindex", false, "ask search engines not to index the site")
	cmd.Flags().BoolVar(&index, "index", false, "allow search engines to index the site")
	cmd.Flags().BoolVar(&newSite, "new", false, "create a new site and replace the directory link")
	cmd.Flags().BoolVar(&includeSecrets, "include-secrets", false, "allow files with obvious secret names")
	cmd.Flags().BoolVar(&followSymlinks, "follow-symlinks", false, "follow symlinks whose resolved targets remain inside the publish root")
	cmd.MarkFlagsMutuallyExclusive("spa", "no-spa")
	cmd.MarkFlagsMutuallyExclusive("noindex", "index")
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
			fmt.Fprintln(cmd.OutOrStdout(), "No sites deployed. Deploy one with `evs sites deploy <dir>`.")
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
		return printSite(cmd, resp.Msg.GetSite())
	}}
}

func printSite(cmd *cobra.Command, site *hostingv1.Site) error {
	out := view(site)
	if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
		return err
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	printer.Table([]string{"NAME", "STATUS", "ACCESS", "VERSION", "FILES", "BYTES", "URL"}, [][]string{{out.Name, out.Status, out.Access, fmt.Sprint(out.Version), fmt.Sprint(out.Files), fmt.Sprint(out.Bytes), out.URL}})
	return nil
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
		out := map[string]any{"hosting_enabled": resp.Msg.GetHostingEnabled(), "anonymous_publishing_enabled": resp.Msg.GetAnonymousPublishingEnabled(), "base_domain": resp.Msg.GetBaseDomain(), "host_label_suffix": resp.Msg.GetHostLabelSuffix()}
		if handled, err := cmdutil.PrintStructured(cmd, out); handled || err != nil {
			return err
		}
		printer, err := cmdutil.Printer(cmd)
		if err != nil {
			return err
		}
		printer.Table([]string{"ENABLED", "ANONYMOUS", "SITE ADDRESS"}, [][]string{{fmt.Sprint(resp.Msg.GetHostingEnabled()), fmt.Sprint(resp.Msg.GetAnonymousPublishingEnabled()), "<name>" + resp.Msg.GetHostLabelSuffix() + "." + resp.Msg.GetBaseDomain()}})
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

func collectFiles(root string, followSymlinks bool) ([]localFile, []string, []string, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, nil, nil, err
	}
	if !info.IsDir() {
		return nil, nil, nil, fmt.Errorf("%s is not a directory", root)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, nil, nil, err
	}
	if filepath.Base(root) == ".everstack" {
		return []localFile{}, []string{}, []string{}, nil
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, nil, nil, err
	}
	matcher, err := loadIgnore(root)
	if err != nil {
		return nil, nil, nil, err
	}
	files := make([]localFile, 0)
	secrets := make([]string, 0)
	skippedSymlinks := make([]string, 0)
	visited := map[string]struct{}{resolvedRoot: {}}
	var walk func(string, string) error
	walk = func(directory, relativeDir string) error {
		entries, err := os.ReadDir(directory)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			relative := path.Join(relativeDir, entry.Name())
			filePath := filepath.Join(directory, entry.Name())
			info, err := os.Lstat(filePath)
			if err != nil {
				return err
			}
			if isVCSPath(relative) {
				continue
			}
			if entry.Name() == ".everstack" && info.IsDir() {
				continue
			}
			if info.Mode()&os.ModeSymlink != 0 {
				resolved, err := filepath.EvalSymlinks(filePath)
				if err != nil {
					return fmt.Errorf("resolve symlink %s: %w", relative, err)
				}
				inside, err := pathInside(resolvedRoot, resolved)
				if err != nil {
					return err
				}
				if !inside {
					return fmt.Errorf("refusing symlink %s: resolved target is outside the publish root", relative)
				}
				resolvedInfo, err := os.Stat(resolved)
				if err != nil {
					return err
				}
				if entry.Name() == ".everstack" && resolvedInfo.IsDir() {
					continue
				}
				if matcher.match(relative, resolvedInfo.IsDir()) {
					continue
				}
				if !followSymlinks {
					skippedSymlinks = append(skippedSymlinks, relative)
					continue
				}
				if resolvedInfo.IsDir() {
					if _, seen := visited[resolved]; seen {
						continue
					}
					visited[resolved] = struct{}{}
					if err := walk(resolved, relative); err != nil {
						return err
					}
					continue
				}
				if !resolvedInfo.Mode().IsRegular() {
					return fmt.Errorf("refusing non-regular file %s", relative)
				}
				if err := addLocalFile(&files, &secrets, relative, resolved, resolvedInfo); err != nil {
					return err
				}
				continue
			}
			if matcher.match(relative, info.IsDir()) {
				if info.IsDir() {
					// Keep walking because a later negation can re-include descendants.
					if err := walk(filePath, relative); err != nil {
						return err
					}
				}
				continue
			}
			if info.IsDir() {
				resolved, err := filepath.EvalSymlinks(filePath)
				if err != nil {
					return err
				}
				if _, seen := visited[resolved]; seen {
					continue
				}
				visited[resolved] = struct{}{}
				if err := walk(filePath, relative); err != nil {
					return err
				}
				continue
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("refusing non-regular file %s", relative)
			}
			if relative == ".gitignore" || relative == ".evsignore" {
				continue
			}
			if err := addLocalFile(&files, &secrets, relative, filePath, info); err != nil {
				return err
			}
		}
		return nil
	}
	err = walk(root, "")
	sort.Slice(files, func(i, j int) bool { return files[i].relative < files[j].relative })
	sort.Strings(secrets)
	sort.Strings(skippedSymlinks)
	return files, secrets, skippedSymlinks, err
}

func addLocalFile(files *[]localFile, secrets *[]string, relative, absolute string, info os.FileInfo) error {
	if len(*files) >= maxSiteFiles {
		return fmt.Errorf("site contains more than %d files, the server limit", maxSiteFiles)
	}
	if info.Size() > maxSiteFileBytes {
		return fmt.Errorf("file %s is %d bytes, exceeding the %d byte server limit", relative, info.Size(), maxSiteFileBytes)
	}
	var total int64
	for _, file := range *files {
		total += file.size
	}
	if total+info.Size() > maxSiteTotalBytes {
		return fmt.Errorf("site is larger than the %d byte server limit", maxSiteTotalBytes)
	}
	file, err := os.Open(absolute)
	if err != nil {
		return err
	}
	defer file.Close()
	hash := sha256.New()
	preview := make([]byte, 512)
	n, err := io.ReadFull(file, preview)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return err
	}
	preview = preview[:n]
	if _, err := hash.Write(preview); err != nil {
		return err
	}
	if _, err := io.Copy(hash, file); err != nil {
		return err
	}
	mimeType := mime.TypeByExtension(strings.ToLower(filepath.Ext(relative)))
	if mimeType == "" {
		mimeType = http.DetectContentType(preview)
	}
	if secretPath(relative) {
		*secrets = append(*secrets, relative)
	}
	*files = append(*files, localFile{relative: relative, absolute: absolute, size: info.Size(), mimeType: mimeType, sha256: hex.EncodeToString(hash.Sum(nil))})
	return nil
}

var sensitiveBaseNames = []string{
	".env", ".npmrc", ".pypirc", ".netrc", ".git-credentials", ".htpasswd",
	"credentials.json", "credentials", "id_rsa", "id_dsa", "id_ecdsa", "id_ed25519",
}

func secretPath(relative string) bool {
	lowerPath := strings.ToLower(filepath.ToSlash(relative))
	base := path.Base(lowerPath)
	for _, name := range sensitiveBaseNames {
		if base == name {
			return true
		}
	}
	if strings.HasPrefix(base, ".env.") && base != ".env.example" && base != ".env.sample" && base != ".env.template" {
		return true
	}
	for _, suffix := range []string{".pem", ".key", ".p12", ".pfx", ".jks", ".keystore", ".tfstate", ".tfstate.backup", ".kubeconfig"} {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	if base == "kubeconfig" || (strings.HasPrefix(base, "service-account") && strings.HasSuffix(base, ".json")) {
		return true
	}
	return strings.HasPrefix(lowerPath, ".aws/") || strings.HasPrefix(lowerPath, ".ssh/") ||
		strings.HasPrefix(lowerPath, ".gnupg/") || lowerPath == ".docker/config.json"
}

func secretFilesError(secrets []string) error {
	displayed := secrets
	suffix := ""
	if len(displayed) > 20 {
		displayed = displayed[:20]
		suffix = fmt.Sprintf(" (and %d more)", len(secrets)-20)
	}
	return fmt.Errorf("refusing to publish files that look like secrets: %s%s; remove them, add them to .evsignore, or pass --include-secrets", strings.Join(displayed, ", "), suffix)
}

func isVCSPath(relative string) bool {
	first, _, _ := strings.Cut(filepath.ToSlash(relative), "/")
	return first == ".git" || first == ".svn" || first == ".hg"
}

func pathInside(root, target string) (bool, error) {
	relative, err := filepath.Rel(root, target)
	if err != nil {
		return false, err
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative), nil
}

type ignoreMatcher struct{ rules []ignoreRule }
type ignoreRule struct {
	regex         *regexp.Regexp
	negate        bool
	hasSlash      bool
	directoryOnly bool
}

func loadIgnore(root string) (ignoreMatcher, error) {
	matcher := ignoreMatcher{}
	for _, filename := range []string{".gitignore", ".evsignore"} {
		data, err := os.ReadFile(filepath.Join(root, filename))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return ignoreMatcher{}, err
		}
		for _, line := range strings.Split(string(data), "\n") {
			raw := strings.TrimSuffix(line, "\r")
			if raw == "" || strings.HasPrefix(raw, "#") {
				continue
			}
			escapedLeading := strings.HasPrefix(raw, `\#`) || strings.HasPrefix(raw, `\!`)
			if escapedLeading {
				raw = raw[1:]
			}
			negate := !escapedLeading && strings.HasPrefix(raw, "!")
			if negate {
				raw = raw[1:]
			}
			if raw == "" {
				continue
			}
			anchored := strings.HasPrefix(raw, "/")
			directoryOnly := strings.HasSuffix(raw, "/")
			raw = strings.TrimSuffix(strings.TrimPrefix(raw, "/"), "/")
			hasSlash := anchored || strings.Contains(raw, "/")
			compiled, err := regexp.Compile("^" + globRegex(raw) + "$")
			if err != nil {
				return ignoreMatcher{}, fmt.Errorf("invalid ignore pattern %q: %w", raw, err)
			}
			matcher.rules = append(matcher.rules, ignoreRule{regex: compiled, negate: negate, hasSlash: hasSlash, directoryOnly: directoryOnly})
		}
	}
	return matcher, nil
}

func (m ignoreMatcher) match(relative string, directory bool) bool {
	ignored := false
	for _, rule := range m.rules {
		if rule.matches(relative, directory) {
			ignored = !rule.negate
		}
	}
	return ignored
}

func (r ignoreRule) matches(relative string, directory bool) bool {
	parts := strings.Split(filepath.ToSlash(relative), "/")
	if !r.hasSlash {
		for index, part := range parts {
			isDirectory := index < len(parts)-1 || directory
			if r.regex.MatchString(part) && (!r.directoryOnly || isDirectory) {
				return true
			}
		}
		return false
	}
	for end := len(parts); end > 0; end-- {
		candidate := strings.Join(parts[:end], "/")
		isDirectory := end < len(parts) || directory
		if r.regex.MatchString(candidate) && (!r.directoryOnly || isDirectory) {
			return true
		}
	}
	return false
}

func globRegex(pattern string) string {
	var out strings.Builder
	for index := 0; index < len(pattern); index++ {
		char := pattern[index]
		if char == '*' {
			if index+1 < len(pattern) && pattern[index+1] == '*' {
				if index+2 < len(pattern) && pattern[index+2] == '/' {
					out.WriteString("(?:.*/)?")
					index += 2
					continue
				}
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
	return out.String()
}

// Pin the inventoried bytes before reserving any storage. A rebuild in
// the source tree during upload must never change an in-flight deployment.
func stageFiles(ctx context.Context, dir string, files []localFile) error {
	for i, f := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if f.size == 0 {
			return fmt.Errorf("empty file %q cannot be published, exclude it in .evsignore", f.relative)
		}
		info, err := os.Lstat(f.absolute)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() != f.size {
			return fmt.Errorf("file %s changed after it was inventoried", f.relative)
		}
		src, err := os.Open(f.absolute)
		if err != nil {
			return err
		}
		if opened, err := src.Stat(); err != nil || !os.SameFile(info, opened) {
			src.Close()
			return fmt.Errorf("file %s changed while staging", f.relative)
		}
		dst, err := os.CreateTemp(dir, "asset-")
		if err != nil {
			src.Close()
			return err
		}
		hash := sha256.New()
		n, copyErr := io.Copy(io.MultiWriter(dst, hash), io.LimitReader(src, f.size+1))
		if err := errors.Join(copyErr, src.Close(), dst.Close()); err != nil {
			return err
		}
		if n != f.size || hex.EncodeToString(hash.Sum(nil)) != f.sha256 {
			return fmt.Errorf("file %s changed after it was inventoried", f.relative)
		}
		files[i].absolute = dst.Name()
	}
	return nil
}

func uploadSite(ctx context.Context, uploads []*hostingv1.FileUpload, byPath map[string]localFile) error {
	// Check the entire plan before the first PUT. Duplicate writes now fail
	// the create-only condition, and missing objects can never finalize.
	if len(uploads) != len(byPath) {
		return errors.New("upload plan does not match the site inventory")
	}
	seen := make(map[string]bool, len(uploads))
	for _, u := range uploads {
		name := u.GetPath()
		target, err := url.Parse(u.GetUploadUrl())
		if _, ok := byPath[name]; !ok || seen[name] || err != nil || target.Hostname() == "" ||
			target.User != nil || (target.Scheme != "http" && target.Scheme != "https") {
			return fmt.Errorf("invalid upload plan for %q", name)
		}
		seen[name] = true
	}
	group, uploadCtx := errgroup.WithContext(ctx)
	group.SetLimit(8)
	for _, u := range uploads {
		if uploadCtx.Err() != nil {
			break
		}
		group.Go(func() error { return uploadFile(uploadCtx, u, byPath[u.GetPath()]) })
	}
	if err := group.Wait(); err != nil {
		return err
	}
	return ctx.Err()
}

func uploadFile(ctx context.Context, upload *hostingv1.FileUpload, file localFile) error {
	info, err := os.Lstat(file.absolute)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() != file.size {
		return fmt.Errorf("file %s changed after it was inventoried", file.relative)
	}
	body, err := os.Open(file.absolute)
	if err != nil {
		return err
	}
	defer body.Close()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, upload.GetUploadUrl(), body)
	if err != nil {
		return err
	}
	req.ContentLength = file.size
	for key, value := range upload.GetHeaders() {
		req.Header.Set(key, value)
	}
	uploadTimeout := uploadBaseTimeout + time.Duration((file.size+(1<<20)-1)/(1<<20))*time.Second
	uploadClient := &http.Client{Timeout: uploadTimeout, CheckRedirect: client.RefuseCrossHostRedirect}
	resp, err := uploadClient.Do(req)
	if err != nil {
		// url.Error includes the presigned query string.
		var requestError *url.Error
		if errors.As(err, &requestError) {
			err = requestError.Err
		}
		return fmt.Errorf("upload %s: %w", file.relative, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("upload %s: server returned HTTP %d", file.relative, resp.StatusCode)
	}
	return nil
}

func publishFailure(err error, version int32) error {
	if version > 1 {
		return fmt.Errorf("could not confirm deployment of version %d, check the live version with evs sites get: %w", version, err)
	}
	return err
}

func newFactory(cmd *cobra.Command) (*client.Factory, error) {
	factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
	return factory, err
}
