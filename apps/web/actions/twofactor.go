package actions

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"rsc.io/qr"

	"app/models"
	"app/totp"
)

// RecoveryCodeCount is how many single-use recovery codes a user gets.
const RecoveryCodeCount = 10

var ErrTwoFactorEnabled = errors.New("two-factor authentication is already enabled")

// StartTwoFactor gives the user a new, unconfirmed TOTP secret and returns it.
func StartTwoFactor(ctx context.Context, user *models.User) (string, error) {
	if user.HasTwoFactor() {
		return "", ErrTwoFactorEnabled
	}
	secret := totp.NewSecret()
	return secret, model.Update(ctx, user, db.Values{
		"two_factor_secret":         secret,
		"two_factor_confirmed_at":   nil,
		"two_factor_last_counter":   nil,
		"two_factor_recovery_codes": nil,
	})
}

// ConfirmTwoFactor turns two-factor authentication on once the user proves
// their app has the secret, and returns the recovery codes to show once.
func ConfirmTwoFactor(ctx context.Context, user *models.User, code string) ([]string, bool, error) {
	if user.HasTwoFactor() || user.TwoFactorSecret == nil {
		return nil, false, nil
	}
	counter, ok := totp.Verify(user.TwoFactorSecret.Value, code, date.Now(ctx), 0)
	if !ok {
		return nil, false, nil
	}
	codes, hashes := newRecoveryCodes()
	return codes, true, model.Update(ctx, user, db.Values{
		"two_factor_confirmed_at":   date.Now(ctx),
		"two_factor_last_counter":   counter,
		"two_factor_recovery_codes": hashes,
	})
}

// VerifyTOTP checks a code from the user's app. A code succeeds at most
// once: the stored counter only moves forward, with a conditional update, so
// two concurrent requests can't both use it.
func VerifyTOTP(ctx context.Context, user *models.User, code string) (bool, error) {
	if !user.HasTwoFactor() {
		return false, nil
	}
	last := int64(0)
	if user.TwoFactorLastCounter != nil {
		last = *user.TwoFactorLastCounter
	}
	counter, ok := totp.Verify(user.TwoFactorSecret.Value, code, date.Now(ctx), last)
	if !ok {
		return false, nil
	}
	res, err := db.Exec(ctx, `update users set two_factor_last_counter = ?
		where id = ? and coalesce(two_factor_last_counter, 0) < ?`, counter, user.ID, counter)
	return affected(res, err)
}

// UseRecoveryCode checks a recovery code and removes it in the same
// conditional update, so it works once.
func UseRecoveryCode(ctx context.Context, user *models.User, code string) (bool, error) {
	code = strings.ToLower(strings.TrimSpace(code))
	if !user.HasTwoFactor() || code == "" {
		return false, nil
	}
	hash := tokenHash(code)
	res, err := db.Exec(ctx, `update users set two_factor_recovery_codes = two_factor_recovery_codes - ?::text
		where id = ? and jsonb_exists(two_factor_recovery_codes, ?)`, hash, user.ID, hash)
	return affected(res, err)
}

// RegenerateRecoveryCodes replaces the user's recovery codes and returns the new ones.
// ErrTwoFactorOff is returned for recovery codes of a user without two-factor.
var ErrTwoFactorOff = errors.New("two-factor authentication is not enabled")

func RegenerateRecoveryCodes(ctx context.Context, user *models.User) ([]string, error) {
	if !user.HasTwoFactor() {
		return nil, ErrTwoFactorOff
	}
	codes, hashes := newRecoveryCodes()
	return codes, model.Update(ctx, user, db.Values{"two_factor_recovery_codes": hashes})
}

// DisableTwoFactor removes the user's secret and recovery codes.
func DisableTwoFactor(ctx context.Context, user *models.User) error {
	return model.Update(ctx, user, db.Values{
		"two_factor_secret":         nil,
		"two_factor_confirmed_at":   nil,
		"two_factor_last_counter":   nil,
		"two_factor_recovery_codes": nil,
	})
}

// TwoFactorQR is a PNG data URI of the QR code that adds secret to an authenticator app.
func TwoFactorQR(issuer, account, secret string) (string, error) {
	code, err := qr.Encode(totp.URI(secret, issuer, account), qr.M)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(code.PNG()), nil
}

// newRecoveryCodes returns codes like "k3j9x-2mq7d" and their sha256 hashes.
func newRecoveryCodes() (codes, hashes []string) {
	for range RecoveryCodeCount {
		t := strings.ToLower(rand.Text()[:10])
		code := t[:5] + "-" + t[5:]
		codes = append(codes, code)
		hashes = append(hashes, tokenHash(code))
	}
	return codes, hashes
}

func affected(res interface{ RowsAffected() (int64, error) }, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
