package org

import (
	"context"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	"github.com/everstacklabs/everstack/internal/cli/client"
	"github.com/everstacklabs/everstack/internal/cli/cmdutil"
	orgv1 "github.com/everstacklabs/everstack/pkg/grpc/everstack/org/v1"
	"github.com/spf13/cobra"
)

type memberView struct {
	UserID   string `json:"user_id" yaml:"user_id"`
	Email    string `json:"email" yaml:"email"`
	Name     string `json:"name,omitempty" yaml:"name,omitempty"`
	Role     string `json:"role" yaml:"role"`
	JoinedAt string `json:"joined_at,omitempty" yaml:"joined_at,omitempty"`
}

type invitationView struct {
	InvitationID  string `json:"invitation_id" yaml:"invitation_id"`
	InvitationURL string `json:"invitation_url,omitempty" yaml:"invitation_url,omitempty"`
	Email         string `json:"email" yaml:"email"`
	Role          string `json:"role" yaml:"role"`
}

type memberRemovalResult struct {
	UserID  string `json:"user_id" yaml:"user_id"`
	Removed bool   `json:"removed" yaml:"removed"`
}

func newMembersCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "members",
		Short: "Manage members of the active organization",
	}
	cmd.AddCommand(newMembersListCmd())
	cmd.AddCommand(dashboardOnly(newMembersInviteCmd(), "inviting a member"))
	cmd.AddCommand(dashboardOnly(newMembersRemoveCmd(), "removing a member"))
	cmd.AddCommand(dashboardOnly(newMembersRoleCmd(), "changing a member's role"))
	return cmd
}

func newMembersListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List organization members",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			factory, err := requireFactory(cmd)
			if err != nil {
				return err
			}
			organization, err := selectedOrganization(cmd.Context(), factory)
			if err != nil {
				return err
			}
			members, err := listMembers(cmd.Context(), factory, organization.GetId())
			if err != nil {
				return err
			}
			views := make([]memberView, 0, len(members))
			for _, member := range members {
				views = append(views, newMemberView(member))
			}
			if handled, err := cmdutil.PrintStructured(cmd, views); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(views))
			for _, member := range views {
				rows = append(rows, []string{member.UserID, member.Email, member.Name, member.Role, member.JoinedAt})
			}
			printer.Table([]string{"USER ID", "EMAIL", "NAME", "ROLE", "JOINED"}, rows)
			return nil
		},
	}
}

func newMembersInviteCmd() *cobra.Command {
	var roleName string
	cmd := &cobra.Command{
		Use:   "invite <email>",
		Short: "Invite a member to the active organization",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			role, err := parseMemberRole(roleName)
			if err != nil {
				return err
			}
			factory, err := requireFactory(cmd)
			if err != nil {
				return err
			}
			organization, err := selectedOrganization(cmd.Context(), factory)
			if err != nil {
				return err
			}
			resp, err := factory.Organizations().InviteMember(cmd.Context(), connect.NewRequest(&orgv1.InviteMemberRequest{
				OrganizationId: organization.GetId(),
				Email:          args[0],
				Role:           role,
			}))
			if err != nil {
				return mapOrgError(err)
			}
			view := invitationView{
				InvitationID:  resp.Msg.GetInvitationId(),
				InvitationURL: resp.Msg.GetInvitationUrl(),
				Email:         args[0],
				Role:          memberRoleName(role),
			}
			if handled, err := cmdutil.PrintStructured(cmd, view); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			printer.Table([]string{"FIELD", "VALUE"}, [][]string{
				{"Invitation ID", view.InvitationID},
				{"Email", view.Email},
				{"Role", view.Role},
				{"Invitation URL", view.InvitationURL},
			})
			return nil
		},
	}
	cmd.Flags().StringVar(&roleName, "role", "member", "member role: owner, admin, member, or viewer")
	return cmd
}

func newMembersRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "remove <user>",
		Short: "Remove a member from the active organization",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			factory, err := requireFactory(cmd)
			if err != nil {
				return err
			}
			organization, err := selectedOrganization(cmd.Context(), factory)
			if err != nil {
				return err
			}
			member, err := findMember(cmd.Context(), factory, organization.GetId(), args[0])
			if err != nil {
				return err
			}
			if !cmdutil.Confirm(cmd, fmt.Sprintf("Remove %q from organization %q?", member.GetEmail(), organization.GetSlug())) {
				return fmt.Errorf("member removal cancelled")
			}
			resp, err := factory.Organizations().RemoveMember(cmd.Context(), connect.NewRequest(&orgv1.RemoveMemberRequest{
				OrganizationId: organization.GetId(),
				UserId:         member.GetUserId(),
			}))
			if err != nil {
				return mapOrgError(err)
			}
			result := memberRemovalResult{UserID: member.GetUserId(), Removed: resp.Msg.GetSuccess()}
			if handled, err := cmdutil.PrintStructured(cmd, result); handled || err != nil {
				return err
			}
			printer, err := cmdutil.Printer(cmd)
			if err != nil {
				return err
			}
			printer.Line(fmt.Sprintf("Removed %s from organization %q.", member.GetEmail(), organization.GetSlug()))
			return nil
		},
	}
}

func newMembersRoleCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "role <user> <role>",
		Short: "Change an organization member role",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			role, err := parseMemberRole(args[1])
			if err != nil {
				return err
			}
			factory, err := requireFactory(cmd)
			if err != nil {
				return err
			}
			organization, err := selectedOrganization(cmd.Context(), factory)
			if err != nil {
				return err
			}
			member, err := findMember(cmd.Context(), factory, organization.GetId(), args[0])
			if err != nil {
				return err
			}
			resp, err := factory.Organizations().UpdateMemberRole(cmd.Context(), connect.NewRequest(&orgv1.UpdateMemberRoleRequest{
				OrganizationId: organization.GetId(),
				UserId:         member.GetUserId(),
				Role:           role,
			}))
			if err != nil {
				return mapOrgError(err)
			}
			if resp.Msg.GetMember() == nil {
				return fmt.Errorf("server returned an empty organization member")
			}
			return printMember(cmd, newMemberView(resp.Msg.GetMember()))
		},
	}
}

func selectedOrganization(ctx context.Context, factory *client.Factory) (*orgv1.Organization, error) {
	slug, err := selectedOrganizationSlug()
	if err != nil {
		return nil, err
	}
	return findListedOrganization(ctx, factory, slug)
}

func listMembers(ctx context.Context, factory *client.Factory, organizationID string) ([]*orgv1.OrganizationMember, error) {
	resp, err := factory.Organizations().ListMembers(ctx, connect.NewRequest(&orgv1.ListMembersRequest{
		OrganizationId: organizationID,
	}))
	if err != nil {
		return nil, mapOrgError(err)
	}
	return resp.Msg.GetMembers(), nil
}

func findMember(ctx context.Context, factory *client.Factory, organizationID, identifier string) (*orgv1.OrganizationMember, error) {
	members, err := listMembers(ctx, factory, organizationID)
	if err != nil {
		return nil, err
	}
	var match *orgv1.OrganizationMember
	for _, member := range members {
		if member.GetUserId() != identifier && !strings.EqualFold(member.GetEmail(), identifier) {
			continue
		}
		if match != nil {
			return nil, fmt.Errorf("more than one member matches %q; use a user ID", identifier)
		}
		match = member
	}
	if match == nil {
		return nil, fmt.Errorf("organization member %q was not found", identifier)
	}
	return match, nil
}

func newMemberView(member *orgv1.OrganizationMember) memberView {
	if member == nil {
		return memberView{}
	}
	return memberView{
		UserID:   member.GetUserId(),
		Email:    member.GetEmail(),
		Name:     member.GetName(),
		Role:     memberRoleName(member.GetRole()),
		JoinedAt: timestampString(member.GetJoinedAt()),
	}
}

func printMember(cmd *cobra.Command, member memberView) error {
	if handled, err := cmdutil.PrintStructured(cmd, member); handled || err != nil {
		return err
	}
	printer, err := cmdutil.Printer(cmd)
	if err != nil {
		return err
	}
	printer.Table([]string{"FIELD", "VALUE"}, [][]string{
		{"User ID", member.UserID},
		{"Email", member.Email},
		{"Name", member.Name},
		{"Role", member.Role},
		{"Joined", member.JoinedAt},
	})
	return nil
}
