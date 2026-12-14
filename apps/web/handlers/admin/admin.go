// Package admin is the area of the instance admin: retention, storage,
// users and API keys (docs/architecture.md, "Retention"). middleware.InstanceAdmin guards
// every route.
package admin

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/middleware"
	"app/models"
)

type RetentionForm struct {
	actions.Retention
}

func (f *RetentionForm) Rules() validation.Rules {
	b := actions.RetentionBounds
	between := func(field *int, kind string) rule.FieldRules {
		return rule.Field(field, rule.Required, rule.Min(b[kind][0]), rule.Max(b[kind][1]))
	}
	return validation.For(f,
		between(&f.Spans, "spans"), between(&f.Events, "events"), between(&f.Transactions, "transactions"),
		between(&f.Logs, "logs"), between(&f.CheckIns, "check_ins"), between(&f.Minute, "minute"),
		rule.Field(&f.Hour, rule.Required, rule.Min(max(b["hour"][0], f.Minute)), rule.Max(b["hour"][1])),
		rule.Field(&f.Day, rule.Required, rule.Min(max(b["day"][0], f.Hour)), rule.Max(b["day"][1])),
	)
}

// Retention shows the retention form. The estimate of what a decrease
// deletes is computed only when the page asks for it, with the proposed
// values in the query.
func Retention(r *web.Request) *web.Response {
	current, err := actions.CurrentRetention(r)
	if err != nil {
		return web.Fail(err)
	}
	return inertia.Render("admin/Retention", inertia.Props{
		"retention": current,
		"bounds":    actions.RetentionBounds,
		"estimate": inertia.Optional(func(ctx context.Context) (map[string]int64, error) {
			proposed, err := r.Query[actions.Retention]()
			if err != nil {
				return nil, err
			}
			if !proposed.Valid() {
				return map[string]int64{}, nil
			}
			return actions.RetentionDeletes(ctx, current.Retention, proposed)
		}),
	})
}

// UpdateRetention saves the retention and its policies. A decrease deletes
// data at the next policy run: it needs the password confirmed.
func UpdateRetention(r *web.Request) *web.Response {
	form, err := r.Validate[RetentionForm]()
	if err != nil {
		return web.Fail(err)
	}
	current, err := actions.CurrentRetention(r)
	if err != nil {
		return web.Fail(err)
	}
	if len(form.Decreases(current.Retention)) > 0 && !date.Now(r).Before(middleware.PasswordConfirmedUntil(r)) {
		return middleware.RequirePassword{}.Handle(r, nil)
	}
	if err := actions.SetRetention(r, form.Retention, models.CurrentUser(r).ID); err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Retention saved.")
	return web.RedirectRoute("admin.retention")
}

// Storage shows the space of every hypertable and aggregate.
func Storage(r *web.Request) *web.Response {
	start := time.Now()
	rows, err := actions.Storage(r)
	if err != nil {
		return web.Fail(err)
	}
	size, err := actions.DatabaseSize(r)
	if err != nil {
		return web.Fail(err)
	}
	return inertia.Render("admin/Storage", inertia.Props{
		"tables": rows, "databaseBytes": size, "elapsedMs": time.Since(start).Milliseconds(),
	})
}

// Users lists the users of the instance, read only.
func Users(r *web.Request) *web.Response {
	users, err := actions.InstanceUsers(r)
	if err != nil {
		return web.Fail(err)
	}
	return inertia.Render("admin/Users", inertia.Props{"users": users})
}

// APIKeys lists every API key of the instance, without secrets.
func APIKeys(r *web.Request) *web.Response {
	keys, err := actions.APIKeys(r, 0)
	if err != nil {
		return web.Fail(err)
	}
	if keys == nil {
		keys = []actions.APIKeyRow{}
	}
	return inertia.Render("admin/ApiKeys", inertia.Props{"keys": keys})
}

// RevokeAPIKey revokes anyone's key.
func RevokeAPIKey(r *web.Request) *web.Response {
	id, err := strconv.ParseInt(r.PathValue("key"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	revoked, err := actions.RevokeAPIKey(r, id, 0)
	if err != nil {
		return web.Fail(err)
	}
	if !revoked {
		return web.Abort(http.StatusNotFound)
	}
	inertia.Flash(r, "status", "Key revoked.")
	return web.RedirectRoute("admin.api-keys")
}
