// Package apikeys lists, creates and revokes the user's API keys of the MCP
// server (docs/architecture.md, "Chiavi API").
package apikeys

import (
	"errors"
	"net/http"
	"strconv"

	"go.laravel.com/config"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

type KeyForm struct {
	Name          string               `json:"name"`
	Permission    models.APIPermission `json:"permission"`
	Organizations []int64              `json:"organizations"`
	ExpiresInDays int64                `json:"expires_in_days"`
}

func (f *KeyForm) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Required, rule.Max(100)),
		rule.Field(&f.Permission, rule.Required, rule.In(models.APIPermissions...)),
		rule.Field(&f.Organizations, rule.Max(100)),
		rule.Field(&f.ExpiresInDays, rule.Required, rule.In(actions.APIKeyDays...)),
	)
}

// Index is the user's keys and the last calls made with them.
func Index(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	keys, err := actions.APIKeys(r, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	calls, err := actions.APIKeyCalls(r, user.ID, 100)
	if err != nil {
		return web.Fail(err)
	}
	organizations, err := models.OrganizationsOf(r, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	if keys == nil {
		keys = []actions.APIKeyRow{}
	}
	if calls == nil {
		calls = []actions.APIKeyCall{}
	}
	return inertia.Render("settings/ApiKeys", inertia.Props{
		"keys":          keys,
		"calls":         calls,
		"organizations": organizations,
		"days":          actions.APIKeyDays,
		"maxKeys":       actions.MaxActiveAPIKeys,
		"mcpUrl":        config.From(r).App.URL,
	})
}

// Created is the flash that shows a new key once.
type Created struct {
	Name  string `json:"name"`
	Token string `json:"token"`
}

// Store creates a key and shows it once. It needs the password confirmed
// recently (middleware.RequirePassword on the route).
func Store(r *web.Request) *web.Response {
	form, err := r.Validate[KeyForm]()
	if err != nil {
		return web.Fail(err)
	}
	token, key, err := actions.CreateAPIKey(r, models.CurrentUser(r), actions.NewAPIKey{
		Name: form.Name, Permission: form.Permission, Organizations: form.Organizations, Days: form.ExpiresInDays,
	})
	switch {
	case errors.Is(err, actions.ErrTooManyAPIKeys):
		return web.Invalid("name", "You have 20 active keys: revoke one first.")
	case errors.Is(err, actions.ErrNotMember):
		return web.Invalid("organizations", "Choose organizations you belong to.")
	case err != nil:
		return web.Fail(err)
	}
	inertia.Flash(r, "apiKey", Created{Name: key.Name, Token: token})
	return web.RedirectRoute("api-keys.index")
}

// Destroy revokes one of the user's keys; anyone else's is 404.
func Destroy(r *web.Request) *web.Response {
	id, err := strconv.ParseInt(r.PathValue("key"), 10, 64)
	if err != nil {
		return web.Abort(http.StatusNotFound)
	}
	revoked, err := actions.RevokeAPIKey(r, id, models.CurrentUser(r).ID)
	if err != nil {
		return web.Fail(err)
	}
	if !revoked {
		return web.Abort(http.StatusNotFound)
	}
	inertia.Flash(r, "status", "Key revoked.")
	return web.RedirectRoute("api-keys.index")
}
