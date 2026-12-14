package models

import "time"

// APIPermission is what an API key may do, on top of what its user may do
// (docs/architecture.md, "Chiavi API").
type APIPermission string

const (
	APIRead      APIPermission = "read"
	APIReadWrite APIPermission = "read_write"
)

var APIPermissions = []APIPermission{APIRead, APIReadWrite}

// APIKey is a personal key of the MCP server. Only its sha256 is stored.
type APIKey struct {
	ID               int64         `json:"id"`
	UserID           int64         `json:"-"`
	Name             string        `json:"name"`
	TokenHash        string        `json:"-"`
	Permission       APIPermission `json:"permission"`
	AllOrganizations bool          `json:"all_organizations"`
	ExpiresAt        time.Time     `json:"expires_at"`
	LastUsedAt       *time.Time    `json:"last_used_at"`
	LastUsedIP       *string       `json:"last_used_ip"`
	RevokedAt        *time.Time    `json:"revoked_at"`
	CreatedAt        time.Time     `json:"created_at"`
	UpdatedAt        time.Time     `json:"-"`
}

func (APIKey) TableName() string { return "api_keys" }

// Active tells whether the key still works at now: not revoked, not expired.
func (k *APIKey) Active(now time.Time) bool {
	return k.RevokedAt == nil && now.Before(k.ExpiresAt)
}
