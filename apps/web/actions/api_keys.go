package actions

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math/big"
	"slices"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// APIKeyDays are the lifetimes an API key may get, in days: it always expires.
var APIKeyDays = []int64{30, 90, 365}

// MaxActiveAPIKeys is how many keys a user may have that are neither revoked
// nor expired.
const MaxActiveAPIKeys = 20

// APIKeyPrefix starts every key, so a leaked one is recognizable.
const APIKeyPrefix = "ronda_"

var (
	ErrTooManyAPIKeys = errors.New("too many active API keys")
	// ErrInvalidAPIKey covers unknown, expired and revoked keys alike.
	ErrInvalidAPIKey = errors.New("invalid API key")
)

// NewAPIKey is what a user asks for: Organizations empty means all of the
// user's organizations, now and later.
type NewAPIKey struct {
	Name          string
	Permission    models.APIPermission
	Organizations []int64
	Days          int64
}

// CreateAPIKey creates a key of the user and returns its token, which only
// the hash in the database matches: callers show it once. The listed
// organizations must be the user's. The user's row is locked, so two
// creations at once can't pass the limit together.
func CreateAPIKey(ctx context.Context, user *models.User, in NewAPIKey) (string, models.APIKey, error) {
	token := newAPIKeyToken()
	var key models.APIKey
	err := db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, `select id from users where id = ? for update`, user.ID); err != nil {
			return err
		}
		now := date.Now(ctx)
		active, err := db.SelectOne[int](ctx, `select count(*) from api_keys
			where user_id = ? and revoked_at is null and expires_at > ?`, user.ID, now)
		if err != nil {
			return err
		}
		if active >= MaxActiveAPIKeys {
			return ErrTooManyAPIKeys
		}
		orgs := slices.Compact(slices.Sorted(slices.Values(in.Organizations)))
		if len(orgs) > 0 {
			mine, err := db.SelectOne[int](ctx, `select count(*) from organization_user
				where user_id = ? and organization_id in (?)`, user.ID, db.In(orgs))
			if err != nil {
				return err
			}
			if mine != len(orgs) {
				return ErrNotMember
			}
		}
		key = models.APIKey{
			UserID:           user.ID,
			Name:             in.Name,
			TokenHash:        HashAPIKey(token),
			Permission:       in.Permission,
			AllOrganizations: len(orgs) == 0,
			ExpiresAt:        now.Add(time.Duration(in.Days) * 24 * time.Hour),
		}
		if err := model.Create(ctx, &key); err != nil {
			return err
		}
		for _, org := range orgs {
			if _, err := db.Exec(ctx, `insert into api_key_organizations (api_key_id, organization_id) values (?, ?)`, key.ID, org); err != nil {
				return err
			}
		}
		return nil
	})
	return token, key, err
}

// RevokeAPIKey revokes a key at once: every request reads the key again. A
// user revokes their own keys (userID); the instance admin any (userID 0).
// It reports whether a key was revoked.
func RevokeAPIKey(ctx context.Context, keyID, userID int64) (bool, error) {
	revoked, err := db.Select[int64](ctx, `update api_keys set revoked_at = ?, updated_at = ?
		where id = ? and (? = 0 or user_id = ?) and revoked_at is null returning id`,
		date.Now(ctx), date.Now(ctx), keyID, userID, userID)
	return len(revoked) > 0, err
}

// APIKeyRow is a key as the settings and the admin area list it.
type APIKeyRow struct {
	models.APIKey
	UserName      string            `json:"user_name"`
	UserEmail     string            `json:"user_email"`
	Organizations db.JSON[[]string] `json:"organizations"`
}

// APIKeys lists the keys of a user, or of everyone when userID is 0, newest
// first, with the names of their organizations.
func APIKeys(ctx context.Context, userID int64) ([]APIKeyRow, error) {
	return db.Select[APIKeyRow](ctx, `
		select k.*, u.name as user_name, u.email as user_email,
			(select coalesce(json_agg(o.name order by o.name), '[]') from api_key_organizations ko
			 join organizations o on o.id = ko.organization_id where ko.api_key_id = k.id) as organizations
		from api_keys k join users u on u.id = k.user_id
		where ? = 0 or k.user_id = ?
		order by k.created_at desc, k.id desc limit 500`, userID, userID)
}

// APIKeyCall is a line of the log of a user's calls.
type APIKeyCall struct {
	TS         time.Time `json:"ts"`
	KeyName    string    `json:"key_name"`
	Tool       string    `json:"tool"`
	Project    *string   `json:"project"`
	Outcome    string    `json:"outcome"`
	DurationMS int64     `json:"duration_ms" db:"duration_ms"`
}

// APIKeyCalls are the last calls made with the user's keys, newest first.
func APIKeyCalls(ctx context.Context, userID int64, limit int) ([]APIKeyCall, error) {
	return db.Select[APIKeyCall](ctx, `
		select c.ts, k.name as key_name, c.tool, o.slug || '/' || p.slug as project, c.outcome, c.duration_ms
		from api_key_calls c join api_keys k on k.id = c.api_key_id
		left join projects p on p.id = c.project_id left join organizations o on o.id = p.organization_id
		where k.user_id = ? order by c.ts desc, c.id desc limit ?`, userID, limit)
}

// LogAPIKeyCall records a call to a tool; projectID is 0 when it named none.
func LogAPIKeyCall(ctx context.Context, keyID int64, tool string, projectID int64, outcome string, took time.Duration) error {
	_, err := db.Exec(ctx, `insert into api_key_calls (api_key_id, ts, tool, project_id, outcome, duration_ms)
		values (?, ?, ?, nullif(?, 0), ?, ?)`, keyID, date.Now(ctx), tool, projectID, outcome, took.Milliseconds())
	return err
}

// APICallRetention is how long the log of the calls is kept.
const APICallRetention = 30 * 24 * time.Hour

// PruneAPIKeyCalls deletes the calls older than APICallRetention: the
// worker's api.prune tick.
func PruneAPIKeyCalls(ctx context.Context) error {
	_, err := db.Exec(ctx, `delete from api_key_calls where ts < ?`, date.Now(ctx).Add(-APICallRetention))
	return err
}

// APIAccess is what a request with a key may reach: the user as they are
// now, and the organizations of the key the user still belongs to, with the
// user's role in each.
type APIAccess struct {
	Key           models.APIKey
	User          models.User
	Organizations []models.OrganizationSummary
}

// CanWrite tells whether the key lets its user change issues; what the user
// may change is still up to their role (models.TriageIssues).
func (a *APIAccess) CanWrite() bool { return a.Key.Permission == models.APIReadWrite }

// AuthenticateAPIKey finds the key of a token and what it may reach now. An
// unknown, expired or revoked key is ErrInvalidAPIKey, and costs the same:
// the lookup by hash always runs, whatever the token looks like.
func AuthenticateAPIKey(ctx context.Context, token string) (APIAccess, error) {
	var a APIAccess
	keys, err := db.Select[models.APIKey](ctx, `select * from api_keys where token_hash = ?`, HashAPIKey(token))
	if err != nil {
		return a, err
	}
	if len(keys) == 0 || !keys[0].Active(date.Now(ctx)) {
		return a, ErrInvalidAPIKey
	}
	a.Key = keys[0]
	if a.User, err = db.SelectOne[models.User](ctx, `select * from users where id = ?`, a.Key.UserID); err != nil {
		return a, err
	}
	a.Organizations, err = db.Select[models.OrganizationSummary](ctx, `
		select o.id, o.name, o.slug, ou.role from organizations o
		join organization_user ou on ou.organization_id = o.id and ou.user_id = ?
		where ? or o.id in (select organization_id from api_key_organizations where api_key_id = ?)
		order by o.name, o.id`, a.User.ID, a.Key.AllOrganizations, a.Key.ID)
	return a, err
}

// TouchAPIKey records the key's last use (ip is the request's, at most 45
// characters), at most once a minute unless the
// address changes, so a busy key isn't a write per request.
func TouchAPIKey(ctx context.Context, keyID int64, ip string) error {
	now := date.Now(ctx)
	_, err := db.Exec(ctx, `update api_keys set last_used_at = ?, last_used_ip = ?
		where id = ? and (last_used_at is null or last_used_at < ? or last_used_ip is distinct from ?)`,
		now, ip, keyID, now.Add(-time.Minute), ip)
	return err
}

// HashAPIKey is what the database holds of a key.
func HashAPIKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

const base62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// apiKeyLength is the base62 length of 32 bytes: 62^43 > 2^256.
const apiKeyLength = 43

// newAPIKeyToken is APIKeyPrefix and 32 random bytes in base62, always
// apiKeyLength characters.
func newAPIKeyToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	n := new(big.Int).SetBytes(b)
	out := make([]byte, apiKeyLength)
	base, mod := big.NewInt(62), new(big.Int)
	for i := apiKeyLength - 1; i >= 0; i-- {
		n.DivMod(n, base, mod)
		out[i] = base62[mod.Int64()]
	}
	return APIKeyPrefix + string(out)
}
