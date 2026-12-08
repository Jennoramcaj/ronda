package mails

import "go.laravel.com/mail"

// ResetPassword carries a password reset link, valid for 60 minutes. It is
// only ever queued, which encrypts it.
type ResetPassword struct {
	Name    string
	Link    string
	Minutes int
}

func (m ResetPassword) Build() mail.Message {
	return mail.Message{Subject: "Reset your Ronda password", View: "mails.reset-password", Data: m}
}

// EmailChangeVerification goes to the new address of an email change, with
// the single-use token that confirms it.
type EmailChangeVerification struct {
	Name  string
	Email string
	Token string
}

func (m EmailChangeVerification) Build() mail.Message {
	return mail.Message{Subject: "Confirm your new email address", View: "mails.verify-email-change", Data: m}
}

// EmailChangeRequested tells the current address that a change was asked for.
type EmailChangeRequested struct {
	Name     string
	NewEmail string
}

func (m EmailChangeRequested) Build() mail.Message {
	return mail.Message{Subject: "Your Ronda email address is changing", View: "mails.email-change-requested", Data: m}
}
