package mails

import (
	"go.laravel.com/mail"
)

// Invitation carries the link that lets someone join an organization. The
// link holds the secret token, so it is only ever queued (encrypted) or shown once.
type Invitation struct {
	Organization string
	Role         string
	InvitedBy    string
	Email        string
	ExpiresAt    string
	Token        string
}

func (m Invitation) Build() mail.Message {
	return mail.Message{
		Subject: "Join " + m.Organization + " on Ronda",
		View:    "mails.invitation",
		Data:    m,
	}
}
