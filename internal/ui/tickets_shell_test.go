package ui

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MartyJRE/claudia/internal/atlassian"
	"github.com/MartyJRE/claudia/internal/claude"
)

// epicShell has costs on ABC-1 (in the sprint, under ABC-100), its subtask
// ABC-50 and ABC-51 from a past sprint, on the epic itself and on a key Jira
// doesn't know.
func epicShell(t *testing.T) *Model {
	t.Helper()
	m := newModelShell(t)
	m.width = 180
	m.atl, m.atlErr = &atlassian.Client{Base: "https://acme.atlassian.net"}, nil
	m.jira.Sprint[0].Parent, m.jira.Sprint[0].ParentSummary = "ABC-100", "Payments epic"
	opus := func(dollars int) map[string]claude.Tokens {
		return map[string]claude.Tokens{"claude-opus-5": {Output: dollars * 40_000}}
	}
	m.ledger = claude.OpenLedger()
	m.ledger.Merge([]claude.SessionCost{
		{ID: "s1", Ticket: "ABC-1", Models: opus(10)},
		{ID: "s2", Ticket: "ABC-50", Models: opus(5)},
		{ID: "s3", Ticket: "ABC-51", Models: opus(20)},
		{ID: "s4", Ticket: "ABC-100", Models: opus(1)},
		{ID: "s5", Ticket: "ABC-999", Models: opus(2)},
	})
	m.usageLoaded = true
	m.reindex()
	return m
}

func TestTicketLookupShell(t *testing.T) {
	m := epicShell(t)
	jira := map[string]atlassian.Issue{
		"ABC-50":  {Key: "ABC-50", Summary: "Subtask", Level: -1, Parent: "ABC-1", Status: "Done", Category: "done"},
		"ABC-51":  {Key: "ABC-51", Summary: "Last sprint", Parent: "ABC-100", Status: "Done", Category: "done"},
		"ABC-100": {Key: "ABC-100", Summary: "Payments epic", Level: 1, Status: "Doing", Category: "indeterminate"},
	}
	var asked [][]string
	fake(t, &fetchTickets, func(_ *atlassian.Client, keys []string) ([]atlassian.Issue, error) {
		slices.Sort(keys)
		asked = append(asked, keys)
		var out []atlassian.Issue
		for _, k := range keys {
			if is, ok := jira[k]; ok {
				out = append(out, is)
			}
		}
		return out, nil
	})
	cmd := m.lookupTickets()
	if m.lookupTickets() != nil {
		t.Error("a second lookup while one runs")
	}
	if _, cmd = m.Update(cmd()); cmd != nil {
		t.Error("everything is known, yet it asks again")
	}
	if len(asked) != 1 || strings.Join(asked[0], " ") != "ABC-100 ABC-50 ABC-51 ABC-999" {
		t.Errorf("asked %v", asked)
	}
	for k, want := range map[string]string{"ABC-1": "ABC-100", "ABC-50": "ABC-100", "ABC-51": "ABC-100", "ABC-100": "ABC-100", "ABC-999": "", "": ""} {
		if got := m.epicOf(k); got != want {
			t.Errorf("epic of %q: %q, want %q", k, got, want)
		}
	}

	// Usage: one epic with all of it, and only the unknown key outside.
	m.listPrefs.Layout = map[string]int{usageLayoutKey: 1}
	m.switchView(vUsage)
	s := screenShell(m)
	containsAllShell(t, "usage", s, "STATUS", "$36.00", "Doing", "Last sprint", "Done", "no epic", "ABC-999")
	var rows []string
	for _, r := range m.vis.costRows {
		rows = append(rows, r.cost.Ticket)
	}
	if got := strings.Join(rows, " "); got != "ABC-100 ABC-51 ABC-1 ABC-50 ABC-100  ABC-999" {
		t.Errorf("rows %q", got)
	}

	// Jira: the story with its subtask, and the epic with past sprints.
	m.switchView(vJira)
	s = screenShell(m)
	containsAllShell(t, "jira", s, "COST", "$15.00")
	m.cur[vJira].pos = slices.IndexFunc(m.vis.jira, func(r jrow) bool { return r.issue.Key == "ABC-1" })
	containsAllShell(t, "story detail", plainShell(m.detailJira()), "cost $15.00 in 2 sessions, epic $36.00")
	m.jira.Sprint = append(m.jira.Sprint, atlassian.Issue{Key: "ABC-52", Summary: "Free so far", Parent: "ABC-100", ParentSummary: "Payments epic"})
	m.jira.Sprint[0].Sprint = nil
	m.reindex()
	containsAllShell(t, "epic row", screenShell(m), "$36.00")
	m.cur[vJira].pos = slices.IndexFunc(m.vis.jira, func(r jrow) bool { return r.issue.Key == "ABC-100" })
	d := plainShell(m.detailJira())
	containsAllShell(t, "epic detail", d, "cost $36.00 in 4 sessions")
	lacksShell(t, "epic detail", d, "epic $")

	// What was looked up survives a restart, and is asked for again when old.
	m.pastTickets = nil
	m.loadCaches()
	if m.pastTickets["ABC-51"].Issue.Summary != "Last sprint" || !m.pastTickets["ABC-999"].fresh() {
		t.Errorf("saved %+v", m.pastTickets)
	}
	for k, p := range m.pastTickets {
		p.At = time.Now().Add(-48 * time.Hour)
		m.pastTickets[k] = p
	}
	m.lookupTickets()()
	if got := strings.Join(asked[len(asked)-1], " "); got != "ABC-100 ABC-999" {
		t.Errorf("after two days, done ones wait a week: %q", got)
	}
}

func TestTicketLookupClimbsShell(t *testing.T) {
	m := epicShell(t)
	m.jira.Sprint[0].Parent = ""
	m.reindex()
	fake(t, &fetchTickets, func(_ *atlassian.Client, keys []string) ([]atlassian.Issue, error) {
		switch {
		case slices.Contains(keys, "ABC-50"):
			return []atlassian.Issue{{Key: "ABC-50", Level: -1, Parent: "ABC-60"}}, nil
		case slices.Contains(keys, "ABC-60"):
			return []atlassian.Issue{{Key: "ABC-60", Parent: "ABC-200"}}, nil
		case slices.Contains(keys, "ABC-200"):
			return []atlassian.Issue{{Key: "ABC-200", Level: 1}}, nil
		}
		return nil, nil
	})
	cmd := m.lookupTickets()
	_, cmd = m.Update(cmd())
	if got := m.epicOf("ABC-50"); got != "ABC-60" {
		t.Errorf("until its parent is known, that stands in: %q", got)
	}
	for cmd != nil {
		_, cmd = m.Update(cmd())
	}
	if got := m.epicOf("ABC-50"); got != "ABC-200" {
		t.Errorf("epic %q", got)
	}
}

func TestTicketLookupFailsShell(t *testing.T) {
	m := epicShell(t)
	fake(t, &fetchTickets, func(*atlassian.Client, []string) ([]atlassian.Issue, error) { return nil, errors.New("503") })
	// A Jira refresh starts the lookup; when it fails, the next one tries again.
	_, cmd := m.Update(fetched{src: srcJira, data: m.jira})
	if cmd == nil {
		t.Fatal("no lookup after a Jira refresh")
	}
	if _, cmd = m.Update(cmd()); cmd != nil || !strings.Contains(m.flash, "ticket costs: 503") {
		t.Errorf("flash %q", m.flash)
	}
	if m.pastTickets != nil || m.lookupTickets() == nil {
		t.Error("a failed lookup is kept")
	}
	m.atl = nil
	if m.ticketsBusy = false; m.lookupTickets() != nil {
		t.Error("a lookup without Jira")
	}
}
