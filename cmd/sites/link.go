package sites

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	hostingv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/hosting/v1"
	"github.com/spf13/cobra"
)

const siteLinkPath = ".everstack/site.json"

var linkedSiteNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,61}[a-z0-9]$`)

type siteLink struct {
	Name string `json:"name"`
	Dir  string `json:"dir"`
}

func readSiteLink() (*siteLink, error) {
	data, err := os.ReadFile(filepath.FromSlash(siteLinkPath))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", siteLinkPath, err)
	}
	var link siteLink
	if err := json.Unmarshal(data, &link); err != nil {
		return nil, fmt.Errorf("%s is not a valid site link: %w", siteLinkPath, err)
	}
	if !linkedSiteNamePattern.MatchString(link.Name) {
		return nil, fmt.Errorf("%s contains invalid site name %q", siteLinkPath, link.Name)
	}
	if link.Dir == "" || !filepath.IsLocal(filepath.FromSlash(link.Dir)) {
		return nil, fmt.Errorf("%s contains invalid directory %q; fix or delete the file", siteLinkPath, link.Dir)
	}
	return &link, nil
}

// insideWorkingDirectory reports whether directory, with every symlink
// resolved, is the working directory or below it.
func insideWorkingDirectory(directory string) (bool, error) {
	workingDirectory, err := os.Getwd()
	if err != nil {
		return false, err
	}
	root, err := filepath.EvalSymlinks(workingDirectory)
	if err != nil {
		return false, err
	}
	target, err := filepath.EvalSymlinks(directory)
	if err != nil {
		return false, err
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(root, target)
	}
	relative, err := filepath.Rel(root, target)
	if err != nil {
		return false, nil
	}
	return filepath.IsLocal(relative) || relative == ".", nil
}

// updateSiteLink records which site and directory this project deploys to,
// when that changed. Failures are reported as warnings.
func updateSiteLink(cmd *cobra.Command, link *siteLink, siteName, directory string, newSite bool) {
	inside, err := insideWorkingDirectory(directory)
	if err != nil || !inside {
		if link == nil || link.Name != siteName {
			fmt.Fprintf(cmd.ErrOrStderr(), "Not linking %s to this directory: %s is outside it. Pass --name %s to deploy to this site again.\n", siteName, directory, siteName)
		}
		return
	}
	linkedDir, err := siteLinkDirectory(directory)
	if err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "Warning: could not record the site link: %v\n", err)
		return
	}
	if link != nil && link.Name == siteName && link.Dir == linkedDir && !newSite {
		return
	}
	if err := writeSiteLink(siteLink{Name: siteName, Dir: linkedDir}); err != nil {
		fmt.Fprintf(cmd.ErrOrStderr(), "Warning: deployed, but could not record the site link: %v\n", err)
		return
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "Linked this directory to %s in %s. Run evs sites deploy to update it.\n", siteName, siteLinkPath)
}

func siteLinkDirectory(directory string) (string, error) {
	workingDirectory, err := os.Getwd()
	if err != nil {
		return "", err
	}
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(workingDirectory, absolute)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(relative), nil
}

func writeSiteLink(link siteLink) (err error) {
	directory := filepath.Dir(filepath.FromSlash(siteLinkPath))
	// Never write through a symlinked .everstack, and never change the
	// permissions of a directory the CLI did not create (in a home directory,
	// .everstack is also the gateway's data directory).
	if err := os.Mkdir(directory, 0o755); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return fmt.Errorf("create %s: %w", directory, err)
		}
		info, statErr := os.Lstat(directory)
		if statErr != nil {
			return fmt.Errorf("inspect %s: %w", directory, statErr)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("%s is not a plain directory; not writing the site link through it", directory)
		}
	}
	data, err := json.Marshal(link)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	temporary, err := os.CreateTemp(directory, "site.json.tmp-")
	if err != nil {
		return fmt.Errorf("create temporary %s: %w", siteLinkPath, err)
	}
	temporaryName := temporary.Name()
	defer func() {
		_ = temporary.Close()
		if err != nil {
			_ = os.Remove(temporaryName)
		}
	}()
	if err = temporary.Chmod(0o644); err != nil {
		return err
	}
	if _, err = temporary.Write(data); err != nil {
		return err
	}
	if err = temporary.Sync(); err != nil {
		return err
	}
	if err = temporary.Close(); err != nil {
		return err
	}
	if err = os.Rename(temporaryName, filepath.FromSlash(siteLinkPath)); err != nil {
		return fmt.Errorf("write %s: %w", siteLinkPath, err)
	}
	return nil
}

func existingSite(cmd *cobra.Command, factory *client.Factory, name string) (*hostingv1.Site, error) {
	if name == "" {
		return nil, nil
	}
	response, err := factory.Sites().GetSite(cmd.Context(), connect.NewRequest(&hostingv1.GetSiteRequest{Slug: name}))
	if connect.CodeOf(err) == connect.CodeNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, cmdutil.MapError(err)
	}
	return response.Msg.GetSite(), nil
}

func linkedSiteUnavailable(err error) bool {
	code := connect.CodeOf(err)
	return code == connect.CodeAlreadyExists || code == connect.CodePermissionDenied
}
