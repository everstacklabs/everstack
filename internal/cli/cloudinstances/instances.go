// Package cloudinstances discovers Everstack Cloud instances for the CLI.
package cloudinstances

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	controlplanev1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/controlplane/v1"
	"golang.org/x/term"
)

// Catalog holds the instances returned for a bearer token.
type Catalog struct {
	Instances []*controlplanev1.GatewayInstance
	orgName   string
	cloudURL  string
	token     string
}

// List fetches the instances in the organization named by the token.
func List(ctx context.Context, cloudURL, token string) (*Catalog, error) {
	org, err := readOrganizationClaims(token)
	if err != nil {
		return nil, err
	}
	factory := client.New(client.Options{APIURL: cloudURL, AccessToken: token})
	resp, err := factory.ControlPlane().ListInstances(ctx, connect.NewRequest(&controlplanev1.ListInstancesRequest{
		OrganizationId: org.ID,
	}))
	if err != nil {
		return nil, fmt.Errorf("list cloud instances: %w", client.MapError(err))
	}
	orgName := org.Slug
	if orgName == "" {
		orgName = org.ID
	}
	return &Catalog{Instances: resp.Msg.GetInstances(), orgName: orgName, cloudURL: cloudURL, token: token}, nil
}

// Select resolves a slug or host among running instances with a gateway URL.
func (c *Catalog) Select(selector string, in io.Reader, prompt io.Writer) (*controlplanev1.GatewayInstance, error) {
	var running []*controlplanev1.GatewayInstance
	var slugs []string
	for _, instance := range c.Instances {
		if instance.GetStatus() != controlplanev1.InstanceStatus_INSTANCE_STATUS_RUNNING ||
			strings.TrimSpace(instance.GetGatewayUrl()) == "" {
			continue
		}
		running = append(running, instance)
		slugs = append(slugs, instance.GetSlug())
	}
	if len(running) == 0 {
		return nil, fmt.Errorf("No running instance in %s. Create one at %s.", c.orgName, c.cloudURL)
	}
	if selector != "" {
		for _, instance := range running {
			gateway, _ := url.Parse(instance.GetGatewayUrl())
			if strings.EqualFold(selector, instance.GetSlug()) || (gateway != nil && strings.EqualFold(selector, gateway.Host)) {
				return instance, nil
			}
		}
		return nil, fmt.Errorf("instance %q is unavailable. Available instances are %s.", selector, strings.Join(slugs, ", "))
	}
	if len(running) == 1 {
		return running[0], nil
	}
	file, ok := in.(*os.File)
	if !ok || !term.IsTerminal(int(file.Fd())) {
		return nil, fmt.Errorf("Choose a running instance with --instance <slug>. Available instances are %s.", strings.Join(slugs, ", "))
	}
	return promptForInstance(in, prompt, running)
}

func promptForInstance(in io.Reader, out io.Writer, instances []*controlplanev1.GatewayInstance) (*controlplanev1.GatewayInstance, error) {
	fmt.Fprintln(out, "Available instances")
	for i, instance := range instances {
		fmt.Fprintf(out, "  %d. %s\n", i+1, instance.GetSlug())
	}
	fmt.Fprintf(out, "Choose an instance by number [1-%d] ", len(instances))
	var choice int
	if _, err := fmt.Fscanln(in, &choice); err != nil || choice < 1 || choice > len(instances) {
		return nil, fmt.Errorf("choose a number from 1 to %d", len(instances))
	}
	return instances[choice-1], nil
}

// Whoami confirms the token works at the selected instance before it is saved.
func (c *Catalog) Whoami(ctx context.Context, instance *controlplanev1.GatewayInstance) (*client.WhoamiResult, error) {
	gateway, err := url.Parse(instance.GetGatewayUrl())
	if err != nil || gateway.Hostname() == "" || gateway.User != nil ||
		(gateway.Scheme != "https" && !(gateway.Scheme == "http" && isLoopback(gateway.Hostname()))) {
		// The organization token goes to this URL: only over TLS, except to
		// a local development gateway.
		return nil, fmt.Errorf("invalid gateway URL for instance %q", instance.GetSlug())
	}
	cloud, err := url.Parse(c.cloudURL)
	if err != nil || strings.EqualFold(authority(gateway), authority(cloud)) {
		return nil, fmt.Errorf("instance %q must use a gateway URL distinct from the Everstack Cloud URL", instance.GetSlug())
	}
	factory := client.New(client.Options{APIURL: gateway.String(), AccessToken: c.token})
	who, err := factory.Whoami(ctx)
	if err != nil {
		return nil, fmt.Errorf("validate instance %q: %w", instance.GetSlug(), err)
	}
	return who, nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func authority(endpoint *url.URL) string {
	port := endpoint.Port()
	if port == "" {
		if endpoint.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return net.JoinHostPort(strings.TrimSuffix(endpoint.Hostname(), "."), port)
}
