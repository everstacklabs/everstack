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
	if link.Dir == "" || filepath.IsAbs(filepath.FromSlash(link.Dir)) {
		return nil, fmt.Errorf("%s contains invalid directory %q", siteLinkPath, link.Dir)
	}
	return &link, nil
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
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", directory, err)
	}
	if err := os.Chmod(directory, 0o755); err != nil {
		return fmt.Errorf("set permissions on %s: %w", directory, err)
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
