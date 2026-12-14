package feature_test

import (
	"fmt"
	"slices"
	"testing"

	"go.laravel.com/db"

	"app/models"
	"app/tests"
)

func TestIssuesAreAssignedFromTheList(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	user := member(t, client, &org, models.Member)
	beta := organization(t, client, "Beta")
	stranger := member(t, client, &beta, models.Owner)
	p := project(t, client, &org, "Shop")
	other := project(t, client, &org, "Other")
	a := storeEvent(t, client, p.ID, "php/unhandled", client.Now(), "")
	b := storeEvent(t, client, p.ID, "php/captured", client.Now(), "")
	foreign := storeEvent(t, client, other.ID, "php/unhandled", client.Now(), "")
	as := client.ActingAs(&user).WithHeader("Referer", "http://example.com/orgs/acme/projects/shop")
	assign := func(assignee any, ids ...int64) map[string]any {
		return map[string]any{"ids": ids, "assignee_id": assignee}
	}
	const path = "/orgs/acme/projects/shop/issues/assignee"

	// An issue of another project, a stranger, no issues, too many: nothing changes.
	as.PutJSON(path, assign(owner.ID, a.IssueID, foreign.IssueID)).AssertNotFound()
	as.PutJSON(path, assign(stranger.ID, a.IssueID)).AssertInvalid("assignee_id")
	as.PutJSON(path, assign(owner.ID)).AssertInvalid("ids")
	many := make([]int64, 101)
	for i := range many {
		many[i] = a.IssueID
	}
	as.PutJSON(path, assign(owner.ID, many...)).AssertInvalid("ids")
	client.AssertDatabaseCount("issue_history", 0)
	client.AssertDatabaseMissing("issues", db.Values{"assignee_id": owner.ID})

	as.PutJSON(path, assign(owner.ID, a.IssueID, b.IssueID)).AssertRedirect("/orgs/acme/projects/shop")
	for _, id := range []int64{a.IssueID, b.IssueID} {
		client.AssertDatabaseHas("issues", db.Values{"id": id, "assignee_id": owner.ID, "assigned_by": user.ID})
		client.AssertDatabaseHas("issue_history", db.Values{"issue_id": id, "user_id": user.ID, "action": "assigned"})
	}
	client.AssertDatabaseHas("issues", db.Values{"id": foreign.IssueID, "assignee_id": nil})
	// Again: no change, no history.
	as.PutJSON(path, assign(owner.ID, a.IssueID, b.IssueID))
	client.AssertDatabaseCount("issue_history", 2)

	as.PutJSON(path, assign(nil, a.IssueID)).AssertRedirect("/orgs/acme/projects/shop")
	client.AssertDatabaseHas("issues", db.Values{"id": a.IssueID, "assignee_id": nil, "assigned_by": nil})

	// Who leaves gives back their issues, and is forgotten as the one who assigned the others.
	as.PutJSON(path, assign(user.ID, a.IssueID))
	confirmed(client.NewBrowser(), &owner).Delete(fmt.Sprintf("/orgs/acme/members/%d", user.ID))
	client.AssertDatabaseHas("issues", db.Values{"id": a.IssueID, "assignee_id": nil, "assigned_by": nil})
	client.AssertDatabaseHas("issues", db.Values{"id": b.IssueID, "assignee_id": owner.ID, "assigned_by": nil})
}

func TestTheIssueListFiltersByAssignee(t *testing.T) {
	client := tests.New(t)
	org := organization(t, client, "Acme")
	owner := member(t, client, &org, models.Owner)
	user := member(t, client, &org, models.Member)
	beta := organization(t, client, "Beta")
	stranger := member(t, client, &beta, models.Owner)
	p := project(t, client, &org, "Shop")
	mine := storeEvent(t, client, p.ID, "php/unhandled", client.Now(), "")
	theirs := storeEvent(t, client, p.ID, "php/captured", client.Now(), "")
	nobodys := storeEvent(t, client, p.ID, "php/message", client.Now(), "")
	as := client.ActingAs(&user)
	as.PutJSON("/orgs/acme/projects/shop/issues/assignee", map[string]any{"ids": []int64{mine.IssueID}, "assignee_id": user.ID})
	as.PutJSON("/orgs/acme/projects/shop/issues/assignee", map[string]any{"ids": []int64{theirs.IssueID}, "assignee_id": owner.ID})

	listed := func(assignee string) ([]int64, string) {
		t.Helper()
		page := as.Get("/orgs/acme/projects/shop?assignee=" + assignee).AssertOK()
		var ids []int64
		for _, row := range page.Prop[[]map[string]any]("issues.data") {
			ids = append(ids, int64(row["id"].(float64)))
		}
		slices.Sort(ids)
		return ids, page.Prop[string]("filters.assignee")
	}
	for _, tt := range []struct {
		assignee, filter string
		want             []int64
	}{
		{"me", "me", []int64{mine.IssueID}},
		{"none", "none", []int64{nobodys.IssueID}},
		{fmt.Sprint(owner.ID), fmt.Sprint(owner.ID), []int64{theirs.IssueID}},
		{fmt.Sprint(stranger.ID), "", []int64{mine.IssueID, theirs.IssueID, nobodys.IssueID}},
		{"1%20or%201=1", "", []int64{mine.IssueID, theirs.IssueID, nobodys.IssueID}},
	} {
		got, filter := listed(tt.assignee)
		if !slices.Equal(got, tt.want) || filter != tt.filter {
			t.Errorf("assignee=%s: issues %v filter %q, want %v %q", tt.assignee, got, filter, tt.want, tt.filter)
		}
	}
}
