// Package org implements organization management commands for the Everstack CLI.
package org

import (
	"context"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	clicfg "github.com/everstacklabs/everstack/internal/cli/config"
	"github.com/everstacklabs/everstack/internal/cli/credentials"
	cliruntime "github.com/everstacklabs/everstack/internal/cli/runtime"
	orgv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/org/v1"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type organizationView struct {
	ID        string `json:"id" yaml:"id"`
	Slug      string `json:"slug" yaml:"slug"`
	Name      string `json:"name" yaml:"name"`
	Role      string `json:"role,omitempty" yaml:"role,omitempty"`
	CreatedAt string `json:"created_at,omitempty" yaml:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty" yaml:"updated_at,omitempty"`
}

type switchResult struct {
	Context      string `json:"context" yaml:"context"`
	Organization string `json:"organization" yaml:"organization"`
	ID           string `json:"id" yaml:"id"`
}

// New creates the `evs org` command group.
func New() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "org",
		Short: "Manage Everstack organizations",
	}
	cmd.AddCommand(newListCmd())
	cmd.AddCommand(newGetCmd())
	cmd.AddCommand(dashboardOnly(newCreateCmd(), "creating an organization"))
	cmd.AddCommand(reloginInstead(newSwitchCmd()))
	cmd.AddCommand(newMembersCmd())
	for _, sub := range cmd.Commands() {
		sub.SilenceUsage = true
		sub.SilenceErrors = true
	}
	return cmd
}

func newListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List organizations available to the logged-in user",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			factory, err := requireFactory(cmd)
			if err != nil {
				return err
			}
			organizations, err := listOrganizations(cmd.Context(), factory)
			if err != nil {
				return err
			}
			views := make([]organizationView, 0, len(organizations))
			for _, organization := range organizations {
				views = append(views, newOrganizationView(organization.GetOrganization(), organization.GetRole()))
			}
			if handled, err := cmdutil.PrintStructured(cmd, views); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(views))
			for _, organization := range views {
				rows = append(rows, []string{organization.ID, organization.Slug, organization.Name, organization.Role, organization.CreatedAt})
			}
			printer.Table([]string{"ID", "SLUG", "NAME", "ROLE", "CREATED"}, rows)
			return nil
		},
	}
}

func newGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get [slug]",
		Short: "Get an organization",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(cmd)
			if err != nil {
				return err
			}
			slug := ""
			if len(args) == 1 {
				slug = args[0]
			} else {
				slug, err = selectedOrganizationSlug()
				if err != nil {
					return err
				}
			}
			listed, err := findListedOrganization(cmd.Context(), factory, slug)
			if err != nil {
				return err
			}
			resp, err := factory.Organizations().GetOrganization(cmd.Context(), connect.NewRequest(&orgv1.GetOrganizationRequest{
				Identifier: &orgv1.GetOrganizationRequest_Slug{Slug: listed.GetSlug()},
			}))
			if err != nil {
				return mapOrgError(err)
			}
			if resp.Msg.GetOrganization() == nil {
				return fmt.Errorf("organization %q was not found", slug)
			}
			return printOrganization(cmd, newOrganizationView(resp.Msg.GetOrganization(), resp.Msg.GetCurrentUserRole()))
		},
	}
}

func newCreateCmd() *cobra.Command {
	var slug string
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create an organization",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(cmd)
			if err != nil {
				return err
			}
			request := &orgv1.CreateOrganizationRequest{Name: args[0]}
			if strings.TrimSpace(slug) != "" {
				request.Slug = &slug
			}
			resp, err := factory.Organizations().CreateOrganization(cmd.Context(), connect.NewRequest(request))
			if err != nil {
				return mapOrgError(err)
			}
			if resp.Msg.GetOrganization() == nil {
				return fmt.Errorf("server returned an empty organization")
			}
			return printOrganization(cmd, newOrganizationView(resp.Msg.GetOrganization(), orgv1.MemberRole_MEMBER_ROLE_OWNER))
		},
	}
	cmd.Flags().StringVar(&slug, "slug", "", "organization slug (generated from the name when omitted)")
	return cmd
}

func newSwitchCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "switch <slug>",
		Short: "Switch the active context to an available organization",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(cmd)
			if err != nil {
				return err
			}
			organization, err := findListedOrganization(cmd.Context(), factory, args[0])
			if err != nil {
				return err
			}
			contextName, err := persistOrganizationSwitch(organization)
			if err != nil {
				return err
			}
			result := switchResult{Context: contextName, Organization: organization.GetSlug(), ID: organization.GetId()}
			if handled, err := cmdutil.PrintStructured(cmd, result); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			printer.Line(fmt.Sprintf("Switched context %q to organization %q.", contextName, organization.GetSlug()))
			return nil
		},
	}
}

func requireFactory(cmd *cobra.Command) (*client.Factory, error) {
	factory, _, err := cmdutil.NewFactory(cmd, cliruntime.Overrides{}, 0)
	return factory, err
}

func listOrganizations(ctx context.Context, factory *client.Factory) ([]*orgv1.OrganizationWithRole, error) {
	resp, err := factory.Organizations().ListOrganizations(ctx, connect.NewRequest(&orgv1.ListOrganizationsRequest{}))
	if err != nil {
		return nil, mapOrgError(err)
	}
	return resp.Msg.GetOrganizations(), nil
}

func findListedOrganization(ctx context.Context, factory *client.Factory, slug string) (*orgv1.Organization, error) {
	organizations, err := listOrganizations(ctx, factory)
	if err != nil {
		return nil, err
	}
	for _, candidate := range organizations {
		organization := candidate.GetOrganization()
		if organization != nil && organization.GetSlug() == slug {
			return organization, nil
		}
	}
	return nil, fmt.Errorf("organization %q was not returned by evs org list. Check evs whoami and sign in to the intended organization with evs login", slug)
}

func selectedOrganizationSlug() (string, error) {
	cfg, err := clicfg.Load()
	if err != nil {
		return "", err
	}
	resolved := clicfg.Resolve(cfg, "", "", "", "", "")
	if resolved.OrgSlug == "" {
		return "", fmt.Errorf("no organization is selected. Run `evs login` to select an organization")
	}
	return resolved.OrgSlug, nil
}

func persistOrganizationSwitch(organization *orgv1.Organization) (string, error) {
	if organization == nil || organization.GetId() == "" || organization.GetSlug() == "" {
		return "", fmt.Errorf("cannot switch to an empty organization")
	}
	cfg, err := clicfg.Load()
	if err != nil {
		return "", err
	}
	contextName := cfg.ActiveContext
	active := cfg.ActiveCtx()
	active.OrgSlug = organization.GetSlug()

	originalToken, err := credentials.Load(contextName)
	if err != nil {
		return "", err
	}
	tokenChanged := !originalToken.IsEmpty()
	if tokenChanged {
		updatedToken := originalToken
		updatedToken.OrgID = organization.GetId()
		updatedToken.OrgSlug = organization.GetSlug()
		if err := credentials.Save(contextName, updatedToken); err != nil {
			return "", fmt.Errorf("save organization credentials: %w", err)
		}
	}

	cfg.SetContext(contextName, active)
	if err := clicfg.Save(cfg); err != nil {
		if tokenChanged {
			_ = credentials.Save(contextName, originalToken)
		}
		return "", fmt.Errorf("save organization context: %w", err)
	}
	return contextName, nil
}

func printOrganization(cmd *cobra.Command, organization organizationView) error {
	if handled, err := cmdutil.PrintStructured(cmd, organization); handled || err != nil {
		return err
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	printer.Table([]string{"FIELD", "VALUE"}, [][]string{
		{"ID", organization.ID},
		{"Slug", organization.Slug},
		{"Name", organization.Name},
		{"Role", organization.Role},
		{"Created", organization.CreatedAt},
		{"Updated", organization.UpdatedAt},
	})
	return nil
}

func newOrganizationView(organization *orgv1.Organization, role orgv1.MemberRole) organizationView {
	if organization == nil {
		return organizationView{}
	}
	return organizationView{
		ID:        organization.GetId(),
		Slug:      organization.GetSlug(),
		Name:      organization.GetName(),
		Role:      memberRoleName(role),
		CreatedAt: timestampString(organization.GetCreatedAt()),
		UpdatedAt: timestampString(organization.GetUpdatedAt()),
	}
}

func memberRoleName(role orgv1.MemberRole) string {
	switch role {
	case orgv1.MemberRole_MEMBER_ROLE_OWNER:
		return "owner"
	case orgv1.MemberRole_MEMBER_ROLE_ADMIN:
		return "admin"
	case orgv1.MemberRole_MEMBER_ROLE_MEMBER:
		return "member"
	case orgv1.MemberRole_MEMBER_ROLE_VIEWER:
		return "viewer"
	default:
		return "unspecified"
	}
}

func parseMemberRole(value string) (orgv1.MemberRole, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "owner":
		return orgv1.MemberRole_MEMBER_ROLE_OWNER, nil
	case "admin":
		return orgv1.MemberRole_MEMBER_ROLE_ADMIN, nil
	case "member":
		return orgv1.MemberRole_MEMBER_ROLE_MEMBER, nil
	case "viewer":
		return orgv1.MemberRole_MEMBER_ROLE_VIEWER, nil
	default:
		return orgv1.MemberRole_MEMBER_ROLE_UNSPECIFIED, fmt.Errorf("invalid role %q; valid roles: owner, admin, member, viewer", value)
	}
}

func timestampString(timestamp *timestamppb.Timestamp) string {
	if timestamp == nil {
		return ""
	}
	return timestamp.AsTime().UTC().Format("2006-01-02T15:04:05Z")
}

// mapOrgError explains an authentication refusal from the organization
// service. That service does not accept the CLI login token or an API key
// yet, so the usual advice ("run evs login", "use an API key") sends people
// in a circle. Everything else goes through the standard mapping.
func mapOrgError(err error) error {
	if connect.CodeOf(err) == connect.CodeUnauthenticated {
		return fmt.Errorf("the server refused this organization request. Reading organizations and members " +
			"from the CLI needs `evs login` (an API key carries no user) and a server version that supports it. " +
			"Until this instance is updated, use the dashboard")
	}
	return cmdutil.MapError(err)
}

// dashboardOnly turns a command the server does not accept from the CLI yet
// into a clear pointer to the dashboard, instead of a request that fails.
// The command stays in the tree so its name is reserved and discoverable.
func dashboardOnly(cmd *cobra.Command, action string) *cobra.Command {
	cmd.Short += " (dashboard only for now)"
	cmd.Args = cobra.ArbitraryArgs
	cmd.RunE = func(*cobra.Command, []string) error {
		return fmt.Errorf("%s is not available from the CLI yet; use the dashboard", action)
	}
	return cmd
}

// reloginInstead replaces `org switch`. A CLI login is issued for one
// organization and the server refuses any request that names another, so
// rewriting the stored organization would only break the login.
func reloginInstead(cmd *cobra.Command) *cobra.Command {
	cmd.Short = "Work in another organization (needs a new login)"
	cmd.Args = cobra.ArbitraryArgs
	cmd.RunE = func(*cobra.Command, []string) error {
		return fmt.Errorf("a CLI login is for one organization. To work in another, run `evs logout`, " +
			"then `evs login` and choose that organization")
	}
	return cmd
}
