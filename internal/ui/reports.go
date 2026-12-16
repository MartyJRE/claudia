package ui

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/MartyJRE/claudia/internal/launch"
	"github.com/MartyJRE/claudia/internal/state"
)

// reportsFile holds what sessions started with `ctl launch` reported back,
// the latest per session.
const reportsFile = "reports.json"

type report struct {
	From     string    `json:"from"` // the launched session
	FromName string    `json:"from_name"`
	To       string    `json:"to"` // the session that launched it; "" from a shell
	Text     string    `json:"text"`
	At       time.Time `json:"at"`
}

// Report records how a session started with `ctl launch` got on, for the
// session that launched it: in claudia's inbox and in its `ctl here`.
func Report(text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New(`say it in a line: claudia ctl report "…"`)
	}
	launched := map[string]string{}
	state.Load(launchedFile, &launched)
	m := Headless()
	r, ok := m.CurrentSession()
	if !ok {
		return errors.New("not inside a Claude session that claudia can see (needs tmux)")
	}
	to, wasLaunched := launched[r.ID]
	if !wasLaunched {
		by := os.Getenv(launch.LaunchedByEnv)
		if by == "" {
			return errors.New("this session wasn't started with `ctl launch`, so there's no one to report to")
		}
		if by != "shell" {
			to = by
		}
	}
	var reps []report
	state.Load(reportsFile, &reps)
	reps = slices.DeleteFunc(reps, func(p report) bool { return p.From == r.ID })
	reps = append(reps, report{From: r.ID, FromName: r.Name(), To: to, Text: text, At: time.Now()})
	return state.Save(reportsFile, reps)
}

// checkReports takes in reports written since the last look.
func (m *Model) checkReports() {
	fi, err := os.Stat(state.Path(reportsFile))
	if err != nil || fi.ModTime().Equal(m.reportsAt) {
		return
	}
	m.reportsAt = fi.ModTime()
	m.reports = nil
	state.Load(reportsFile, &m.reports)
	m.refilter()
}

func (m *Model) reportItems() []inboxItem {
	var out []inboxItem
	for _, p := range m.reports {
		where := p.FromName
		if where == "" {
			where = p.From
		}
		to, _ := m.sessionByID(p.To)
		out = append(out, inboxItem{
			id: fmt.Sprintf("rep:%s:%d", p.From, p.At.Unix()), kind: kReport, where: where, who: "claude",
			text: oneLine(p.Text), since: p.At, sess: to, rep: p,
		})
	}
	return out
}

// openReport goes to the session that launched the reporting one, to act on
// it, or else to the reporting session itself.
func (m *Model) openReport(it inboxItem) (row, bool) {
	if r, ok := m.sessionByID(it.rep.To); ok && r.live() {
		return r, true
	}
	if r, ok := m.sessionByID(it.rep.From); ok && r.live() {
		return r, true
	}
	return row{}, false
}
