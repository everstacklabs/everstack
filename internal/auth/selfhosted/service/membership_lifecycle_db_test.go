package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/everstacklabs/everstack/internal/auth/selfhosted/domain"
	"github.com/everstacklabs/everstack/internal/auth/selfhosted/repository"
	"github.com/everstacklabs/everstack/internal/auth/sessionlive/sessionlivetest"
)

// Membership lifecycle on a self-hosted gateway: who may become an owner,
// and when. Real Postgres; requires EVS_SESSION_TEST_DSN.

const lifecyclePassword = "Correct-Horse-Battery-9"

type lifecycleEnv struct {
	*sessionlivetest.Env
	auth *SelfHostedAuthService
	orgs *OrganizationService
}

// newLifecycleEnv returns a fresh self-hosted database with no users and no
// organizations, as a newly installed instance has.
func newLifecycleEnv(t *testing.T) *lifecycleEnv {
	t.Helper()
	e := sessionlivetest.NewCE(t)
	// The organization columns the repository reads arrived in a later
	// migration than the one NewCE applies.
	ddl, err := os.ReadFile("../../../database/migrations/sql/postgres/organizations_billing_columns_20260501234812/up.sql")
	if err != nil {
		t.Fatal(err)
	}
	e.Exec(t, `SET search_path TO everstack; `+string(ddl))
	e.Exec(t, `DELETE FROM everstack.users`)
	cfg := &domain.InternalConfig{Session: domain.SessionConfig{CookieName: "everstack_session", MaxAge: time.Hour}}
	orgRepo := repository.NewOrganizationRepository(e.DB)
	auth := NewSelfHostedAuthService(cfg,
		repository.NewUserRepository(e.DB),
		repository.NewSessionRepository(e.DB),
		repository.NewCredentialsRepository(e.DB),
		repository.NewInvitationRepository(e.DB),
		repository.NewMagicLinkRepository(e.DB),
		orgRepo,
		nil,
	)
	return &lifecycleEnv{Env: e, auth: auth, orgs: NewOrganizationService(orgRepo, nil)}
}

// addPasswordUser creates a user who can sign in with lifecyclePassword and
// belongs to no organization.
func (e *lifecycleEnv) addPasswordUser(t *testing.T, email string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	e.Exec(t, `INSERT INTO everstack.users (id, external_id, email) VALUES ($1, $2, $3)`, id, "local:"+id.String(), email)
	hash, err := HashPassword(lifecyclePassword)
	if err != nil {
		t.Fatal(err)
	}
	e.Exec(t, `INSERT INTO everstack.user_credentials (user_id, password_hash) VALUES ($1, $2)`, id, hash)
	return id
}

func (e *lifecycleEnv) count(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	if err := e.DB.Get(&n, q, args...); err != nil {
		t.Fatalf("count %q: %v", q, err)
	}
	return n
}

func (e *lifecycleEnv) owners(t *testing.T, orgID uuid.UUID) int {
	t.Helper()
	return e.count(t, `SELECT COUNT(*) FROM everstack.organization_members WHERE organization_id = $1 AND role = 'owner'`, orgID)
}

func (e *lifecycleEnv) memberships(t *testing.T, userID uuid.UUID) int {
	t.Helper()
	return e.count(t, `SELECT COUNT(*) FROM everstack.organization_members WHERE user_id = $1`, userID)
}

func (e *lifecycleEnv) sessions(t *testing.T, userID uuid.UUID) int {
	t.Helper()
	return e.count(t, `SELECT COUNT(*) FROM everstack.sessions WHERE user_id = $1`, userID)
}

// registerOwner runs first-run registration and returns the owner and the
// organization it created.
func (e *lifecycleEnv) registerOwner(t *testing.T) (uuid.UUID, uuid.UUID) {
	t.Helper()
	u, _, err := e.auth.Register(context.Background(), "owner@example.test", lifecyclePassword, nil, nil, nil)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	if len(u.Organizations) != 1 || u.Organizations[0].Role != domain.RoleOwner {
		t.Fatalf("Register organizations = %+v, want one owner membership", u.Organizations)
	}
	return u.User.ID, u.Organizations[0].ID
}

// A member removed from the instance's organization keeps their password.
// Signing in again must not put them back into any organization, let alone
// as an owner.
func TestRemovedMemberSigningInAgainGetsNoMembership(t *testing.T) {
	ctx := context.Background()
	for name, remove := range map[string]func(e *lifecycleEnv, ownerID, orgID, memberID uuid.UUID) error{
		"team removal": func(e *lifecycleEnv, ownerID, orgID, memberID uuid.UUID) error {
			return e.auth.RemoveTeamMember(ctx, ownerID, memberID, []uuid.UUID{orgID})
		},
		"organization removal": func(e *lifecycleEnv, ownerID, orgID, memberID uuid.UUID) error {
			return e.orgs.RemoveMember(ctx, ownerID, orgID, memberID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newLifecycleEnv(t)
			ownerID, orgID := e.registerOwner(t)
			memberID := e.addPasswordUser(t, "member@example.test")
			if err := e.orgs.orgRepo.AddMemberSimple(ctx, orgID, memberID, domain.RoleMember); err != nil {
				t.Fatal(err)
			}
			if _, _, err := e.auth.Login(ctx, "member@example.test", lifecyclePassword, nil, nil); err != nil {
				t.Fatalf("member login: %v", err)
			}

			if err := remove(e, ownerID, orgID, memberID); err != nil {
				t.Fatalf("remove: %v", err)
			}
			// Removal ends every session the member held, so nothing they
			// already have keeps working.
			if n := e.sessions(t, memberID); n != 0 {
				t.Errorf("removed member still has %d session(s)", n)
				e.Exec(t, `DELETE FROM everstack.sessions WHERE user_id = $1`, memberID)
			}

			// The password still checks out, but there is nothing to sign in
			// to: the login is refused and no session is minted.
			u, session, err := e.auth.Login(ctx, "member@example.test", lifecyclePassword, nil, nil)
			if !errors.Is(err, ErrNoOrganization) {
				t.Fatalf("login after removal: user=%+v err=%v, want ErrNoOrganization", u, err)
			}
			if session != nil || e.sessions(t, memberID) != 0 {
				t.Fatalf("login after removal minted a session")
			}
			if n := e.memberships(t, memberID); n != 0 {
				t.Fatalf("login after removal created %d membership(s)", n)
			}
			if n := e.owners(t, orgID); n != 1 {
				t.Fatalf("owners = %d, want the original 1", n)
			}
		})
	}
}

func TestFirstRunBootstrapMakesExactlyOneOwner(t *testing.T) {
	ctx := context.Background()
	e := newLifecycleEnv(t)
	const n = 8

	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, n)
	close(start)
	wg.Wait()
	ok := 0
	for i, err := range errs {
		switch {
		case err == nil:
			ok++
		default:
			t.Fatalf("login %d: %v", i, err)
		}
	}
	if ok != 1 {
	}

	if got := e.count(t, `SELECT COUNT(*) FROM everstack.organizations`); got != 1 {
		t.Fatalf("organizations = %d, want 1", got)
	}
	if got := e.count(t, `SELECT COUNT(*) FROM everstack.organization_members WHERE role = 'owner'`); got != 1 {
		t.Fatalf("owners = %d, want 1", got)
	}
}

// Registration is the first-run path. Two people registering at once on a
// fresh instance must not both become owners: one registers, the other is
// told the instance already has an owner and leaves no account behind.
func TestConcurrentFirstRegistrationMakesExactlyOneOwner(t *testing.T) {
	ctx := context.Background()
	e := newLifecycleEnv(t)
	const n = 6
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, _, errs[i] = e.auth.Register(ctx, fmt.Sprintf("first%d@example.test", i), lifecyclePassword, nil, nil, nil)
		}(i)
	}
	close(start)
	wg.Wait()

	ok := 0
	for i, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrInstanceHasOwner):
		default:
			t.Fatalf("register %d: %v", i, err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d registrations succeeded, want 1", ok)
	}
	if got := e.count(t, `SELECT COUNT(*) FROM everstack.users`); got != 1 {
		t.Fatalf("users = %d, want only the registered owner", got)
	}
	if got := e.count(t, `SELECT COUNT(*) FROM everstack.organization_members WHERE role = 'owner'`); got != 1 {
		t.Fatalf("owners = %d, want 1", got)
	}
}

// Two owners leaving (or being removed) at the same moment must not leave
// the organization with no owner. The check and the delete have to be one
// atomic step, so this runs many rounds to give an interleaving a chance.
func TestConcurrentLastOwnerRemovalKeepsAnOwner(t *testing.T) {
	ctx := context.Background()
	e := newLifecycleEnv(t)
	a, orgID := e.registerOwner(t)
	b := e.addPasswordUser(t, "second-owner@example.test")

	for round := 0; round < 40; round++ {
		for _, id := range []uuid.UUID{a, b} {
			if err := e.orgs.orgRepo.AddMemberSimple(ctx, orgID, id, domain.RoleOwner); err != nil {
				t.Fatal(err)
			}
		}
		var wg sync.WaitGroup
		start := make(chan struct{})
		for _, id := range []uuid.UUID{a, b} {
			wg.Add(1)
			go func(id uuid.UUID) {
				defer wg.Done()
				<-start
				_ = e.orgs.RemoveMember(ctx, id, orgID, id) // each owner leaves
			}(id)
		}
		close(start)
		wg.Wait()
		if n := e.owners(t, orgID); n < 1 {
			t.Fatalf("round %d: both owners left; the organization has no owner", round)
		}
	}
}

// The same race through role changes: two owners demoting each other at the
// same moment must not leave the organization with no owner.
func TestConcurrentOwnerDemotionKeepsAnOwner(t *testing.T) {
	ctx := context.Background()
	e := newLifecycleEnv(t)
	a, orgID := e.registerOwner(t)
	b := e.addPasswordUser(t, "second-owner@example.test")

	for round := 0; round < 40; round++ {
		for _, id := range []uuid.UUID{a, b} {
			if err := e.orgs.orgRepo.AddMemberSimple(ctx, orgID, id, domain.RoleOwner); err != nil {
				t.Fatal(err)
			}
		}
		var wg sync.WaitGroup
		start := make(chan struct{})
		for _, pair := range [][2]uuid.UUID{{a, b}, {b, a}} {
			wg.Add(1)
			go func(actor, target uuid.UUID) {
				defer wg.Done()
				<-start
				_, _ = e.orgs.UpdateMemberRole(ctx, actor, orgID, target, domain.RoleAdmin)
			}(pair[0], pair[1])
		}
		close(start)
		wg.Wait()
		if n := e.owners(t, orgID); n < 1 {
			t.Fatalf("round %d: both owners demoted; the organization has no owner", round)
		}
	}
}

// What an invitation grants is checked against the inviter's role when it is
// accepted. A demotion of the inviter that is in flight at that moment must
// either be seen or wait for the acceptance; the acceptance may not read the
// old role and then insert after the demotion lands.
func TestInviterDemotionDuringAcceptanceIsSeen(t *testing.T) {
	ctx := context.Background()
	e := newLifecycleEnv(t)
	_, orgID := e.registerOwner(t)
	inviter := e.addPasswordUser(t, "inviter@example.test")
	if err := e.orgs.orgRepo.AddMemberSimple(ctx, orgID, inviter, domain.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	inv, err := repository.NewInvitationRepository(e.DB).Create(ctx, "invitee@example.test", domain.RoleAdmin, &inviter, &orgID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	// Demote the inviter in a transaction that stays open while the
	// invitation is accepted.
	demotion, err := e.DB.BeginTxx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := demotion.ExecContext(ctx,
		`UPDATE everstack.organization_members SET role = 'member' WHERE organization_id = $1 AND user_id = $2`, orgID, inviter); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := e.auth.AcceptInvitation(ctx, inv.Token, lifecyclePassword, nil, nil, nil)
		done <- err
	}()
	time.Sleep(300 * time.Millisecond)
	if err := demotion.Commit(); err != nil {
		t.Fatal(err)
	}

	if err := <-done; !errors.Is(err, ErrInvitationRevoked) {
		t.Fatalf("accept during the inviter's demotion: err = %v, want ErrInvitationRevoked", err)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM everstack.organization_members om JOIN everstack.users u ON u.id = om.user_id WHERE u.email = 'invitee@example.test'`); n != 0 {
		t.Fatalf("invitee joined with %d membership(s) granted by a demoted inviter", n)
	}
	if n := e.count(t, `SELECT COUNT(*) FROM everstack.users WHERE email = 'invitee@example.test'`); n != 0 {
		t.Fatalf("refused acceptance left %d account(s) behind", n)
	}
}

// A refused sign-in tells a removed member to ask for an invitation, so an
// invitation must be able to bring them back: the owner can invite their
// address, and they accept with the password they already have (not a new
// one), returning with the invited role and nothing more.
func TestRemovedMemberCanBeInvitedBack(t *testing.T) {
	ctx := context.Background()
	e := newLifecycleEnv(t)
	ownerID, orgID := e.registerOwner(t)
	memberID := e.addPasswordUser(t, "member@example.test")
	if err := e.orgs.orgRepo.AddMemberSimple(ctx, orgID, memberID, domain.RoleMember); err != nil {
		t.Fatal(err)
	}
	if err := e.auth.RemoveTeamMember(ctx, ownerID, memberID, []uuid.UUID{orgID}); err != nil {
		t.Fatalf("remove: %v", err)
	}

	owner, err := e.auth.userRepo.GetWithOrganizations(ctx, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	invite, err := e.auth.InviteTeamMember(ctx, owner, "", "member@example.test", domain.RoleMember, 0)
	if err != nil {
		t.Fatalf("invite a removed member: %v", err)
	}

	// The wrong password neither joins nor signs in.
	if _, _, err := e.auth.AcceptInvitation(ctx, invite.Invitation.Token, "Wrong-Password-123", nil, nil, nil); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("accept with the wrong password: err = %v, want ErrInvalidCredentials", err)
	}
	if n := e.memberships(t, memberID); n != 0 {
		t.Fatalf("wrong password created %d membership(s)", n)
	}

	u, session, err := e.auth.AcceptInvitation(ctx, invite.Invitation.Token, lifecyclePassword, nil, nil, nil)
	if err != nil {
		t.Fatalf("accept with the existing password: %v", err)
	}
	if u.User.ID != memberID || session == nil {
		t.Fatalf("accept returned user %s session %v, want the existing account signed in", u.User.ID, session)
	}
	if len(u.Organizations) != 1 || u.Organizations[0].ID != orgID || u.Organizations[0].Role != domain.RoleMember {
		t.Fatalf("organizations = %+v, want member of the inviting organization", u.Organizations)
	}
	if _, _, err := e.auth.Login(ctx, "member@example.test", lifecyclePassword, nil, nil); err != nil {
		t.Fatalf("login after rejoining: %v", err)
	}
}
