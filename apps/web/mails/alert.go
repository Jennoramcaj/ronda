package mails

import (
	"fmt"
	"strings"

	"go.laravel.com/mail"
)

// Alert is the email of an alert delivery. Titles and culprits come from
// SDKs: the view escapes them, and the subject never contains them.
type Alert struct {
	Test         bool
	Channel      string
	Organization string
	Project      string
	ProjectURL   string
	Headline     string
	Summary      bool
	Issues       []AlertLine
	Monitors     []AlertMonitorLine
	More         int
	Subject      string
}

// AlertMonitorLine is a monitor's change; its slug comes from an SDK.
type AlertMonitorLine struct {
	Change       string
	Slug         string
	Environment  string
	LastCheckin  string
	NextExpected string
}

type AlertLine struct {
	Kind         string
	Title        string
	Culprit      string
	Level        string
	TimesSeen    int64
	Environments string
	URL          string
}

func (m Alert) Build() mail.Message {
	return mail.Message{Subject: m.Subject, View: "mails.alert", Data: m}
}

// AlertHeadline counts the issues of a delivery: "New issue", "3 new issues,
// 1 regression".
func AlertHeadline(newIssues, regressions int) string {
	switch {
	case regressions == 0 && newIssues == 1:
		return "New issue"
	case newIssues == 0 && regressions == 1:
		return "Regression"
	}
	var parts []string
	if newIssues > 0 {
		parts = append(parts, plural(newIssues, "new issue", "new issues"))
	}
	if regressions > 0 {
		parts = append(parts, plural(regressions, "regression", "regressions"))
	}
	return joinParts(parts)
}

// MonitorHeadline counts the monitors of a delivery: "Monitor missed",
// "2 monitors failed, 1 recovered".
func MonitorHeadline(missed, failed, recovered int) string {
	switch {
	case missed == 1 && failed+recovered == 0:
		return "Monitor missed"
	case failed == 1 && missed+recovered == 0:
		return "Monitor failed"
	case recovered == 1 && missed+failed == 0:
		return "Monitor recovered"
	}
	var parts []string
	for _, p := range []struct {
		n    int
		verb string
	}{{missed, "missed"}, {failed, "failed"}, {recovered, "recovered"}} {
		if p.n == 0 {
			continue
		}
		if len(parts) == 0 {
			parts = append(parts, plural(p.n, "monitor", "monitors")+" "+p.verb)
		} else {
			parts = append(parts, fmt.Sprintf("%d %s", p.n, p.verb))
		}
	}
	return strings.Join(parts, ", ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func joinParts(parts []string) string {
	if len(parts) == 0 {
		return "No issues"
	}
	if len(parts) == 2 {
		return parts[0] + ", " + parts[1]
	}
	return parts[0]
}

// ChangeHeadline counts the issues users changed: "Issue changed", "30
// issues changed".
func ChangeHeadline(changed int) string {
	if changed == 1 {
		return "Issue changed"
	}
	return fmt.Sprintf("%d issues changed", changed)
}
