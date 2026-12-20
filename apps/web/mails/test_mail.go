package mails

import "go.laravel.com/mail"

// TestMail is the test of /admin/mail, sent to the instance admin.
type TestMail struct {
	Name string
}

func (m TestMail) Build() mail.Message {
	return mail.Message{Subject: "Ronda test mail", View: "mails.test-mail", Data: m}
}
