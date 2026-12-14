package mails

import "go.laravel.com/mail"

// IssueActivity is a personal email about issues someone is assigned to or
// assigned: what users did to them. Titles come from SDKs and names from
// users: the view escapes them, and the subject never contains them.
type IssueActivity struct {
	Organization string
	Project      string
	ProjectURL   string
	Headline     string
	Changes      []ActivityLine
	More         int
	Subject      string
}

// ActivityLine is one change: "Ann resolved", then the issue.
type ActivityLine struct {
	Actor   string
	Change  string
	Title   string
	Culprit string
	URL     string
}

func (m IssueActivity) Build() mail.Message {
	return mail.Message{Subject: m.Subject, View: "mails.issue-activity", Data: m}
}
