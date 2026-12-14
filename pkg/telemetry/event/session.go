package event

import (
	"errors"
	"time"
)

// Session is one counted unit of release health (docs/architecture.md,
// "Release health"): an update of a session, from a `session` item, or a
// group of a `sessions` item, in the counts the server sums.
//
// An update counts as started when it is the session's first (init), and
// as exited, crashed, abnormal or unhandled when it has that status, which
// is terminal, so once per session. Errored says whether it shows the
// session errored (errors > 0, or a terminal status other than exited):
// the server counts errored sessions distinct by SID. A group's counts are
// the SDK's own: every session in it is closed, so started is their sum.
type Session struct {
	Timestamp   time.Time // the update's timestamp, or the group's started minute; zero when absent
	SID         [16]byte  // zero for a group, or for a session sent without sid
	DID         string    // the user or device id as sent: the caller hashes it before storing
	Release     string
	Environment string
	Aggregate   bool // a group of a `sessions` item

	Started, Exited, Crashed, Abnormal, Unhandled int
	// ErroredCount is a group's sessions that exited with errors; an update
	// says Errored instead.
	ErroredCount int
	Errored      bool
}

// Session limits.
const (
	MaxSessionAggregates = 100
	maxSessionCount      = 1_000_000
	maxDID               = 256
)

var terminalStatuses = map[string]bool{"exited": true, "crashed": true, "abnormal": true, "unhandled": true}

// ParseSession decodes a `session` item: one update of one session. An
// update without a release or with an unknown status is an error.
func ParseSession(payload []byte, lim Limits) (*Session, error) {
	lim = lim.withDefaults()
	m, err := decode(payload, lim)
	if err != nil {
		return nil, err
	}
	attrs, _ := m["attrs"].(map[string]any)
	s := &Session{
		Timestamp:   timestamp(m["timestamp"]),
		DID:         limit(cleanString(str(m["did"]), lim.MaxString), maxDID),
		Release:     limit(cleanString(str(attrs["release"]), lim.MaxString), 200),
		Environment: limit(cleanString(str(attrs["environment"]), lim.MaxString), 200),
	}
	if s.Release == "" {
		return nil, errors.New("session: no release")
	}
	s.SID, _ = parseID(str(m["sid"]))
	status := str(m["status"])
	if status == "" {
		status = "ok"
	}
	if status != "ok" && !terminalStatuses[status] {
		return nil, errors.New("session: unknown status")
	}
	if init, _ := m["init"].(bool); init {
		s.Started = 1
	}
	switch status {
	case "exited":
		s.Exited = 1
	case "crashed":
		s.Crashed = 1
	case "abnormal":
		s.Abnormal = 1
	case "unhandled":
		s.Unhandled = 1
	}
	errs, _ := wholeNumber(m["errors"])
	s.Errored = errs > 0 || (terminalStatuses[status] && status != "exited")
	return s, nil
}

// ParseSessions decodes a `sessions` item: groups of sessions the SDK has
// already counted, by the minute they started. It keeps the first
// MaxSessionAggregates valid groups and returns how many it dropped.
func ParseSessions(payload []byte, lim Limits) ([]Session, int, error) {
	lim = lim.withDefaults()
	m, err := decode(payload, lim)
	if err != nil {
		return nil, 0, err
	}
	attrs, _ := m["attrs"].(map[string]any)
	release := limit(cleanString(str(attrs["release"]), lim.MaxString), 200)
	if release == "" {
		return nil, 0, errors.New("sessions: no release")
	}
	environment := limit(cleanString(str(attrs["environment"]), lim.MaxString), 200)
	groups, _ := m["aggregates"].([]any)
	var out []Session
	dropped := 0
	for _, g := range groups {
		gm, ok := g.(map[string]any)
		if !ok || len(out) == MaxSessionAggregates {
			dropped++
			continue
		}
		count := func(key string) int {
			n, ok := wholeNumber(gm[key])
			if !ok || n < 0 {
				return 0
			}
			return min(n, maxSessionCount)
		}
		s := Session{
			Timestamp: timestamp(gm["started"]), DID: limit(cleanString(str(gm["did"]), lim.MaxString), maxDID),
			Release: release, Environment: environment, Aggregate: true,
			Crashed: count("crashed"), Abnormal: count("abnormal"), Unhandled: count("unhandled"),
			ErroredCount: count("errored"),
		}
		s.Exited = count("exited") + s.ErroredCount
		s.Started = s.Exited + s.Crashed + s.Abnormal + s.Unhandled
		if s.Started == 0 {
			dropped++
			continue
		}
		out = append(out, s)
	}
	return out, dropped, nil
}
