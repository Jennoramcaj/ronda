package feature_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/laraveltest"
	"go.laravel.com/mail"
	"go.laravel.com/mailtest"

	"app/database/factories"
	"app/mails"
	"app/models"
	"app/tests"
)

func TestOnlyTheInstanceAdminCreatesOrganizations(t *testing.T) {
	client := tests.New(t)
	admin := client.Create(factories.User, func(u *models.User) { u.IsAdmin = true })
	other := client.Create(factories.User)

	client.ActingAs(&other).Get("/organizations/create").AssertForbidden()
	client.ActingAs(&other).Post("/organizations", form("name", "Evil")).AssertForbidden()

	client.ActingAs(&admin).Post("/organizations", form("name", "Acme Inc")).AssertRedirect("/orgs/acme-inc/projects/create")
	client.ActingAs(&admin).Get("/orgs/acme-inc").AssertRedirect("/settings/two-factor")
	client.AssertDatabaseHas("organizations", db.Values{"slug": "acme-inc"})
	client.AssertDatabaseHas("organization_user", db.Values{"user_id": admin.ID, "role": "owner"})

	// Slugs stay unique.
	withTwoFactor(t, client, &admin)
	client.ActingAs(&admin).Post("/organizations", form("name", "Acme  Inc!")).AssertRedirect("/orgs/acme-inc-2/projects/create")
}

func TestOnlyOwnersRenameTheOrganization(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	admin := member(t, client, &org, models.Admin)

	client.ActingAs(&admin).Put("/orgs/acme", form("name", "Hacked")).AssertForbidden()
	client.ActingAs(&owner).Put("/orgs/acme", form("name", "Acme Corp")).AssertRedirect("/orgs/acme/settings")
	client.AssertDatabaseHas("organizations", db.Values{"slug": "acme", "name": "Acme Corp"})
}

func confirmed(client *laraveltest.Client, user *models.User) *laraveltest.Client {
	as := client.ActingAs(user)
	as.Post("/confirm-password", form("password", "password")).AssertValid()
	return as
}

func TestRolesChangeOnlyByOwnersAndKeepAnOwner(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	admin := member(t, client, &org, models.Admin)
	user := member(t, client, &org, models.Member)

	confirmed(client.NewBrowser(), &admin).Put(fmt.Sprintf("/orgs/acme/members/%d", user.ID), form("role", "admin")).AssertForbidden()

	as := confirmed(client, &owner)
	as.Put(fmt.Sprintf("/orgs/acme/members/%d", user.ID), form("role", "admin")).AssertRedirect("/orgs/acme/members")
	client.AssertDatabaseHas("organization_user", db.Values{"user_id": user.ID, "role": "admin"})
	as.Put(fmt.Sprintf("/orgs/acme/members/%d", user.ID), form("role", "root")).AssertInvalid("role")

	// The last owner can't step down.
	as.Put(fmt.Sprintf("/orgs/acme/members/%d", owner.ID), form("role", "member")).AssertInvalid("member")
	client.AssertDatabaseHas("organization_user", db.Values{"user_id": owner.ID, "role": "owner"})
}

func TestPromotedMembersMustSetUpTwoFactor(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	user := member(t, client, &org, models.Member)
	other := login(client.NewBrowser(), user.Email)
	other.Get("/orgs/acme/members").AssertOK()

	confirmed(client, &owner).Put(fmt.Sprintf("/orgs/acme/members/%d", user.ID), form("role", "admin"))
	other.Get("/orgs/acme/members").AssertRedirect("/settings/two-factor")
}

func TestRemovingMembers(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	admin := member(t, client, &org, models.Admin)
	user := member(t, client, &org, models.Member)
	path := func(u models.User) string { return fmt.Sprintf("/orgs/acme/members/%d", u.ID) }

	asAdmin := confirmed(client.NewBrowser(), &admin)
	asAdmin.Delete(path(owner)).AssertForbidden()
	asAdmin.Delete(path(user)).AssertRedirect("/orgs/acme/members")
	client.AssertDatabaseMissing("organization_user", db.Values{"user_id": user.ID})

	asOwner := confirmed(client, &owner)
	asOwner.Delete(path(user)).AssertNotFound()
	asOwner.Delete(path(owner)).AssertInvalid("member")
	asOwner.Delete(path(admin)).AssertRedirect("/orgs/acme/members")
}

func TestRemovingAMemberNeedsARecentPassword(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	user := member(t, client, &org, models.Member)

	client.ActingAs(&owner).WithHeader("Referer", "http://example.com/orgs/acme/members").
		Delete(fmt.Sprintf("/orgs/acme/members/%d", user.ID)).AssertFlash("confirmPassword", true)
	client.AssertDatabaseHas("organization_user", db.Values{"user_id": user.ID})
}

func TestTheLastOwnerCannotLeave(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	user := member(t, client, &org, models.Member)

	client.ActingAs(&owner).Delete("/orgs/acme/membership").AssertInvalid("member")
	client.AssertDatabaseHas("organization_user", db.Values{"user_id": owner.ID, "role": "owner"})

	client.ActingAs(&user).Delete("/orgs/acme/membership").AssertRedirect("/")
	client.AssertDatabaseMissing("organization_user", db.Values{"user_id": user.ID})
}

// invite creates an invitation as inviter and returns its link.
func invite(t *testing.T, client *laraveltest.Client, inviter *models.User, email, role string) string {
	t.Helper()
	res := client.ActingAs(inviter).Post("/orgs/acme/invitations", form("email", email, "role", role)).
		AssertRedirect("/orgs/acme/members")
	link := res.Flash[string]("invitationLink")
	if !strings.Contains(link, "/invitations/") {
		t.Fatalf("invitation link = %q", link)
	}
	return strings.TrimPrefix(link, "http://example.com")
}

func TestInvitationsAreEmailedAndStoredAsHashes(t *testing.T) {
	client := tests.New(t)
	emails := mailtest.New(client)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)

	link := invite(t, client, &owner, "New@Example.com", "admin")
	token := strings.TrimPrefix(link, "/invitations/")

	emails.AssertQueued(func(m mails.Invitation, email mail.QueuedEmail) bool {
		return m.Token == token && email.HasTo("new@example.com")
	})
	client.AssertDatabaseMissing("invitations", db.Values{"token_hash": token})
	client.AssertDatabaseHas("invitations", db.Values{"email": "new@example.com", "role": "admin"})

	client.ActingAs(&owner).Post("/orgs/acme/invitations", form("email", "new@example.com", "role", "member")).AssertInvalid("email")
	client.ActingAs(&owner).Post("/orgs/acme/invitations", form("email", owner.Email, "role", "member")).AssertInvalid("email")
}

func TestAdminsInviteOnlyMembers(t *testing.T) {
	client := tests.New(t)
	mailtest.New(client)
	org := organization(t, client, "Acme")
	admin := member(t, client, &org, models.Admin)
	user := member(t, client, &org, models.Member)

	client.ActingAs(&user).Post("/orgs/acme/invitations", form("email", "x@example.com", "role", "member")).AssertForbidden()
	client.ActingAs(&admin).Post("/orgs/acme/invitations", form("email", "x@example.com", "role", "admin")).AssertForbidden()
	invite(t, client, &admin, "x@example.com", "member")
}

func TestANewPersonJoinsThroughTheLink(t *testing.T) {
	client := tests.New(t)
	mailtest.New(client)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	link := invite(t, client, &owner, "new@example.com", "member")

	guest := client.NewBrowser()
	guest.Get(link).AssertOK().AssertInertia("invitations/Show").AssertProp("mode", "register").AssertPropMissing("token_hash")
	guest.Post(link, form("name", "New", "password", strongPassword, "password_confirmation", strongPassword)).
		AssertRedirect("/orgs/acme").AssertAuthenticated()
	client.AssertDatabaseHas("users", db.Values{"email": "new@example.com"})
	client.AssertDatabaseMissing("users", db.Values{"email": "new@example.com", "email_verified_at": nil})

	// Used once.
	client.NewBrowser().Get(link).AssertNotFound().AssertInertia("invitations/Invalid")
}

func TestAnExistingUserAcceptsOnlyWithTheInvitedEmail(t *testing.T) {
	client := tests.New(t)
	mailtest.New(client)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	invited := client.Create(factories.User, func(u *models.User) { u.Email = "invited@example.com" })
	stranger := client.Create(factories.User)
	link := invite(t, client, &owner, invited.Email, "member")

	client.NewBrowser().Get(link).AssertOK().AssertProp("mode", "login")
	client.NewBrowser().Post(link, form("name", "Imposter", "password", strongPassword, "password_confirmation", strongPassword)).
		AssertRedirect("/login").AssertGuest()

	client.ActingAs(&stranger).Get(link).AssertOK().AssertProp("mode", "wrongAccount")
	client.ActingAs(&stranger).Post(link, nil).AssertNotFound()
	client.AssertDatabaseMissing("organization_user", db.Values{"user_id": stranger.ID})

	client.ActingAs(&invited).Post(link, nil).AssertRedirect("/orgs/acme")
	client.AssertDatabaseHas("organization_user", db.Values{"user_id": invited.ID, "role": "member"})
}

func TestExpiredRevokedAndUnknownInvitationsLookTheSame(t *testing.T) {
	client := tests.New(t)
	mailtest.New(client)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)

	expired := invite(t, client, &owner, "a@example.com", "member")
	revoked := invite(t, client, &owner, "b@example.com", "member")
	var id int64
	if err := db.SelectOneInto(client.Context(), &id, `select id from invitations where email = 'b@example.com'`); err != nil {
		t.Fatal(err)
	}
	client.ActingAs(&owner).Delete(fmt.Sprintf("/orgs/acme/invitations/%d", id)).AssertRedirect("/orgs/acme/members")
	client.Travel(73 * time.Hour)

	for _, link := range []string{expired, revoked, "/invitations/not-a-real-token"} {
		client.NewBrowser().Get(link).AssertNotFound().AssertInertia("invitations/Invalid")
		client.NewBrowser().Post(link, form("name", "X", "password", strongPassword, "password_confirmation", strongPassword)).
			AssertNotFound().AssertInertia("invitations/Invalid")
	}
	client.AssertDatabaseCount("users", 1)
}

func TestInvitationLinksAreThrottledPerIP(t *testing.T) {
	client := tests.New(t)

	for range 10 {
		client.Get("/invitations/guess").AssertNotFound()
	}
	client.Get("/invitations/guess").AssertTooManyRequests()
	client.WithIP("203.0.113.9").Get("/invitations/guess").AssertNotFound()
}
