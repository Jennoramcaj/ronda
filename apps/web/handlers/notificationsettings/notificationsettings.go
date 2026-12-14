// Package notificationsettings turns the user's personal emails on and off:
// about issues assigned to them, and about status changes of issues they are
// assigned to or assigned.
package notificationsettings

import (
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/web"

	"app/models"
)

// Settings are the user's personal emails, on unless turned off.
type Settings struct {
	Assigned      bool `json:"assigned" db:"assigned"`
	StatusChanged bool `json:"status_changed" db:"status_changed"`
}

func (f *Settings) Rules() validation.Rules { return validation.For(f) }

// Of reads a user's settings: both on when they never changed them.
func Of(r *web.Request, userID int64) (Settings, error) {
	rows, err := db.Select[Settings](r, `select assigned, status_changed from notification_settings where user_id = ?`, userID)
	if err != nil || len(rows) == 0 {
		return Settings{Assigned: true, StatusChanged: true}, err
	}
	return rows[0], nil
}

func Update(r *web.Request) *web.Response {
	form, err := r.Validate[Settings]()
	if err != nil {
		return web.Fail(err)
	}
	_, err = db.Exec(r, `
		insert into notification_settings (user_id, assigned, status_changed, updated_at) values (?, ?, ?, ?)
		on conflict (user_id) do update set assigned = excluded.assigned, status_changed = excluded.status_changed,
			updated_at = excluded.updated_at`, models.CurrentUser(r).ID, form.Assigned, form.StatusChanged, date.Now(r))
	if err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Notification settings saved.")
	return web.RedirectRoute("settings.edit")
}
