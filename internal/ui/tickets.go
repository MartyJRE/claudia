package ui

import (
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/MartyJRE/claudia/internal/atlassian"
	"github.com/MartyJRE/claudia/internal/state"
)

// The Jira lists only hold open sprints, while the cost ledger goes back
// further. Tickets with a cost, and their parents, that the lists don't have
// are looked up and kept in ticketsFile.

const ticketsFile = "cache-tickets.json"

type pastTicket struct {
	Issue atlassian.Issue `json:"issue"` // without a key when Jira doesn't know it
	At    time.Time       `json:"at"`
}

func (t pastTicket) fresh() bool {
	keep := 24 * time.Hour
	if t.Issue.Category == "done" {
		keep *= 7
	}
	return time.Since(t.At) < keep
}

type ticketsMsg struct {
	asked  []string
	issues []atlassian.Issue
	err    error
}

// issue is a ticket from the Jira lists, or one looked up.
func (m *Model) issue(key string) (atlassian.Issue, bool) {
	if is, ok := m.ix.Issues[key]; ok {
		return is, true
	}
	is := m.pastTickets[key].Issue
	return is, is.Key != ""
}

func (m *Model) parentOf(key string) string {
	is, _ := m.issue(key)
	return is.Parent
}

// epicOf is the epic a ticket counts under, itself when it is one. A parent
// that isn't looked up yet passes for the epic.
func (m *Model) epicOf(key string) string {
	seen := map[string]bool{}
	for k := key; k != "" && !seen[k]; k = m.parentOf(k) {
		seen[k] = true
		if is, ok := m.issue(k); is.Level >= 1 || (!ok && k != key) {
			return k
		}
	}
	return ""
}

// lookupTickets asks Jira about the ledger's tickets and their parents that
// claudia doesn't know. Each answer may name parents to ask about next.
func (m *Model) lookupTickets() tea.Cmd {
	if m.atl == nil || m.ticketsBusy {
		return nil
	}
	var ask []string
	seen := map[string]bool{}
	for _, t := range m.ledger.Tickets() {
		for k := t.Ticket; k != "" && !seen[k]; k = m.parentOf(k) {
			seen[k] = true
			if _, listed := m.ix.Issues[k]; !listed && !m.pastTickets[k].fresh() {
				ask = append(ask, k)
			}
		}
	}
	if len(ask) == 0 {
		return nil
	}
	m.ticketsBusy = true
	atl := m.atl
	return func() tea.Msg {
		issues, err := fetchTickets(atl, ask)
		return ticketsMsg{ask, issues, err}
	}
}

// applyTickets keeps the answer, unknown keys too, and looks up the parents it
// named. A failed lookup waits for the next Jira refresh.
func (m *Model) applyTickets(msg ticketsMsg) tea.Cmd {
	m.ticketsBusy = false
	if msg.err != nil {
		m.setFlash("ticket costs: "+msg.err.Error(), true)
		return nil
	}
	if m.pastTickets == nil {
		m.pastTickets = map[string]pastTicket{}
	}
	now := time.Now()
	for _, k := range msg.asked {
		m.pastTickets[k] = pastTicket{At: now}
	}
	for _, is := range msg.issues {
		m.pastTickets[is.Key] = pastTicket{is, now}
	}
	_ = state.Save(ticketsFile, m.pastTickets)
	m.reindex()
	return m.lookupTickets()
}
