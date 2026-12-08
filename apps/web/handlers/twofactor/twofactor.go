// Package twofactor sets up and turns off two-factor authentication.
package twofactor

import (
	"go.laravel.com/config"
	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

// Show is the 2FA page. While a setup is pending it shows the QR code and
// the secret for manual entry: the only page that ever carries the secret.
func Show(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	required, err := user.NeedsTwoFactor(r)
	if err != nil {
		return web.Fail(err)
	}
	props := inertia.Props{"enabled": user.HasTwoFactor(), "required": required}
	if !user.HasTwoFactor() && user.TwoFactorSecret != nil {
		secret := user.TwoFactorSecret.Value
		qr, err := actions.TwoFactorQR(config.From(r).App.Name, user.Email, secret)
		if err != nil {
			return web.Fail(err)
		}
		props["setup"] = map[string]string{"qr": qr, "secret": secret}
	}
	if user.HasTwoFactor() && user.TwoFactorRecoveryCodes != nil {
		props["recoveryCodesLeft"] = len(user.TwoFactorRecoveryCodes.V)
	}
	return inertia.Render("settings/TwoFactor", props)
}

// Store starts a setup with a new secret.
func Store(r *web.Request) *web.Response {
	if _, err := actions.StartTwoFactor(r, models.CurrentUser(r)); err != nil {
		return web.Fail(err)
	}
	return web.RedirectRoute("two-factor.show")
}

type Confirmation struct {
	Code string `json:"code"`
}

func (f *Confirmation) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Code, rule.Required, rule.Max(10)))
}

// Update confirms the setup with a code from the app, and shows the
// recovery codes once.
func Update(r *web.Request) *web.Response {
	form, err := r.Validate[Confirmation]()
	if err != nil {
		return web.Fail(err)
	}
	codes, ok, err := actions.ConfirmTwoFactor(r, models.CurrentUser(r), form.Code)
	if err != nil {
		return web.Fail(err)
	}
	if !ok {
		return web.Invalid("code", "The code is invalid. Check the time on your device and try again.")
	}
	inertia.Flash(r, "recoveryCodes", codes)
	inertia.Flash(r, "status", "Two-factor authentication is on.")
	return web.RedirectRoute("two-factor.show")
}

// Destroy turns two-factor authentication off, for users who may work without it.
func Destroy(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	required, err := user.NeedsTwoFactor(r)
	if err != nil {
		return web.Fail(err)
	}
	if required {
		return web.Invalid("two_factor", "Owners and admins can't turn off two-factor authentication.")
	}
	if err := actions.DisableTwoFactor(r, user); err != nil {
		return web.Fail(err)
	}
	inertia.Flash(r, "status", "Two-factor authentication is off.")
	return web.RedirectRoute("two-factor.show")
}
