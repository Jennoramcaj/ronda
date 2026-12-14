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
	"app/handlers/invitations"
	"app/mails"
	"app/models"
	"app/tests"
)

func invitationID(t *testing.T, client *laraveltest.Client, email string) int64 {
	t.Helper()
	var id int64
	if err := db.SelectOneInto(client.Context(), &id, `select id from invitations where email = ?`, email); err != nil {
		t.Fatal(err)
	}
	return id
}

func renewalPath(id int64) string { return fmt.Sprintf("/orgs/acme/invitations/%d/token", id) }

func TestInvitationsExpireAfterTheChosenDays(t *testing.T) {
	client := tests.New(t)
	client.FreezeSecond()
	emails := mailtest.New(client)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	as := client.ActingAs(&owner)

	as.Post("/orgs/acme/invitations", form("email", "a@example.com", "role", "member", "expires_in_days", "5")).
		AssertInvalid("expires_in_days")
	res := as.Post("/orgs/acme/invitations", form("email", "a@example.com", "role", "member", "expires_in_days", "1")).
		AssertRedirect("/orgs/acme/members")
	link := res.Flash[invitations.Link]("invitationLink")
	if want := client.Now().Add(24 * time.Hour); !link.ExpiresAt.Equal(want) || !link.Emailed {
		t.Errorf("link = %+v, want expiry %v and emailed", link, want)
	}
	emails.AssertQueued(func(m mails.Invitation, email mail.QueuedEmail) bool {
		return email.HasTo("a@example.com") && m.Email == "a@example.com" && m.Role == "member" &&
			m.ExpiresAt == client.Now().Add(24*time.Hour).UTC().Format("2006-01-02 15:04 UTC")
	})
	invite(t, client, &owner, "b@example.com", "member")
	client.AssertDatabaseHas("invitations", db.Values{"email": "b@example.com", "expires_at": client.Now().Add(7 * 24 * time.Hour)})

	client.Travel(25 * time.Hour)
	path := strings.TrimPrefix(link.URL, "http://example.com")
	client.NewBrowser().Get(path).AssertNotFound().AssertInertia("invitations/Invalid")
	as.Post(renewalPath(invitationID(t, client, "a@example.com")), form("delivery", "link")).AssertNotFound()
}

func TestANewInvitationLinkVoidsTheOldOne(t *testing.T) {
	client := tests.New(t)
	client.FreezeSecond()
	emails := mailtest.New(client)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	invited := client.Create(factories.User, func(u *models.User) { u.Email = "new@example.com" })
	first := invite(t, client, &owner, "new@example.com", "member")
	id := invitationID(t, client, "new@example.com")

	res := client.ActingAs(&owner).Post(renewalPath(id), form("delivery", "link")).AssertRedirect("/orgs/acme/members")
	copied := res.Flash[invitations.Link]("invitationLink")
	second := strings.TrimPrefix(copied.URL, "http://example.com")
	if second == first || copied.Emailed || !copied.ExpiresAt.Equal(client.Now().Add(7*24*time.Hour)) {
		t.Fatalf("copied link = %+v, first %s", copied, first)
	}
	client.NewBrowser().Get(first).AssertNotFound().AssertInertia("invitations/Invalid")

	client.ActingAs(&owner).Post(renewalPath(id), form("delivery", "email")).AssertRedirect("/orgs/acme/members").
		AssertFlash("status", "We've emailed a new link to new@example.com. The previous link no longer works.")
	var third string
	emails.AssertQueued(func(m mails.Invitation, email mail.QueuedEmail) bool {
		if email.HasTo("new@example.com") && "/invitations/"+m.Token != first {
			third = "/invitations/" + m.Token
		}
		return third != ""
	})
	client.NewBrowser().Get(second).AssertNotFound().AssertInertia("invitations/Invalid")
	client.ActingAs(&invited).Post(third, nil).AssertRedirect("/orgs/acme")
	client.AssertDatabaseHas("organization_user", db.Values{"user_id": invited.ID, "role": "member"})
}

func TestNewInvitationLinksAreLimited(t *testing.T) {
	client := tests.New(t)
	mailtest.New(client)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	invite(t, client, &owner, "new@example.com", "member")
	id := invitationID(t, client, "new@example.com")

	for range 10 {
		client.ActingAs(&owner).Post(renewalPath(id), form("delivery", "email")).AssertRedirect("/orgs/acme/members")
	}
	hash, _ := db.SelectOne[string](client.Context(), `select token_hash from invitations where id = ?`, id)
	client.ActingAs(&owner).Post(renewalPath(id), form("delivery", "link")).AssertRedirect("/orgs/acme/members").
		AssertFlash("status", "Too many new invitation links: try again later.")
	client.AssertDatabaseHas("invitations", db.Values{"id": id, "token_hash": hash})
	client.Travel(time.Hour)
	client.ActingAs(&owner).Post(renewalPath(id), form("delivery", "link")).AssertRedirect("/orgs/acme/members")
	client.AssertDatabaseMissing("invitations", db.Values{"id": id, "token_hash": hash})
}

func TestAdminsRenewOnlyMemberInvitations(t *testing.T) {
	client := tests.New(t)
	mailtest.New(client)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	admin := member(t, client, &org, models.Admin)
	plain := member(t, client, &org, models.Member)
	invite(t, client, &owner, "boss@example.com", "admin")
	invite(t, client, &owner, "dev@example.com", "member")
	boss, dev := invitationID(t, client, "boss@example.com"), invitationID(t, client, "dev@example.com")

	client.ActingAs(&admin).Post(renewalPath(boss), form("delivery", "link")).AssertForbidden()
	client.ActingAs(&plain).Post(renewalPath(dev), form("delivery", "link")).AssertForbidden()
	client.ActingAs(&admin).Post(renewalPath(dev), form("delivery", "nope")).AssertInvalid("delivery")
	client.ActingAs(&admin).Post(renewalPath(dev), form("delivery", "link")).AssertRedirect("/orgs/acme/members")
	client.ActingAs(&owner).Post(renewalPath(boss), form("delivery", "link")).AssertRedirect("/orgs/acme/members")
}
