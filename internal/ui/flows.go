package ui

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/MartyJRE/claudia/internal/claude"
	"github.com/MartyJRE/claudia/internal/flow"
	"github.com/MartyJRE/claudia/internal/launch"
)

// Workflows: a ticket's way through the steps of a file in the workflows dir.

// checkFlows takes in workflow files that changed while claudia runs.
func (m *Model) checkFlows() {
	changed, err := flow.Reload()
	before := m.flows
	if err != nil {
		m.setFlash("workflow left out: "+strings.ReplaceAll(err.Error(), "\n", "; "), true)
		m.flashAt = time.Now().Add(20 * time.Second)
	}
	m.loadFlows()
	if changed && len(flow.All()) > 0 {
		m.fetchedAt[srcJira] = time.Time{} // for the queues
	}
	if changed || !reflect.DeepEqual(before, m.flows) {
		m.refilter()
	}
}

// loadFlows reads the runs, which the watcher and the steps' own sessions
// write too. Without a workflow the database isn't touched.
func (m *Model) loadFlows() {
	if len(flow.All()) == 0 {
		m.flows = flow.State{}
		return
	}
	if s, err := m.flowDB(); err == nil {
		m.flows = s.State()
		rep := flow.LoadReports()
		m.flows.Report = rep.All(flow.All())
		m.flowUse, m.flowErrs = map[string]float64{}, map[string]string{}
		for _, f := range flow.All() {
			m.flowUse[f.ID] = m.flowUsage(f)
			if e := cmp.Or(rep.Errs[f.ID], m.jira.QueueErrs[f.ID]); e != "" {
				m.flowErrs[f.ID] = oneLine(e)
			}
		}
	}
}

func (m *Model) flowDB() (*flow.Store, error) {
	if m.flowStore == nil {
		s, err := openFlows()
		if err != nil {
			return nil, err
		}
		m.flowStore = s
	}
	return m.flowStore, nil
}

func (m *Model) flowTicket(key string) flow.Ticket {
	is, ok := m.ix.Issues[key]
	return flow.Ticket{Key: key, Type: is.Type, Status: is.Status, Labels: is.Labels, Known: ok, Closed: is.Category == "done"}
}

func (m *Model) progress(f flow.Flow, key string) flow.Progress {
	return m.flows.Progress(f, m.flowTicket(key))
}

// flowIntents are the workflows that fit the ticket or have it already. under
// is the id of the one it's in the middle of.
func (m *Model) flowIntents(key, summary string) (out []intent, under string) {
	for _, f := range flow.All() {
		p := m.progress(f, key)
		if len(f.Steps) == 0 || !p.Started() && !f.Match.Has(m.flowTicket(key)) {
			continue
		}
		it := intent{id: "flow:" + f.ID, label: f.Label, start: func(m *Model) (tea.Model, tea.Cmd) { return m.pickStep(f, key, summary) }}
		if i, more := p.Next(); more {
			it.label += ": " + p.Stages[i].Step.Name
			it.hint = fmt.Sprintf("workflow, step %d of %d", i+1, len(p.Stages))
			if p.Started() {
				it.hint = strings.TrimPrefix(it.hint, "workflow, ") + " · " + stageText(p.Stages[i])
				under = it.id
			}
		} else {
			it.hint = "workflow, finished"
		}
		out = append(out, it)
	}
	return out, under
}

// stageText says in a few words where a step stands.
func stageText(g flow.Stage) string {
	switch g.State {
	case flow.Approve:
		return "waits for your OK"
	case flow.Running:
		return "running"
	case flow.Waiting:
		return "asks: " + oneLine(g.Run.Text)
	case flow.Failed:
		return "failed: " + oneLine(g.Run.Text)
	case flow.Done:
		if g.Run.Text == "" {
			return "done"
		}
		return "done: " + oneLine(g.Run.Text)
	case flow.Skipped:
		return "skipped on this ticket"
	case flow.Elsewhere:
		return oneLine(g.Run.Text)
	}
	return startText[g.Step.Start]
}

var startText = map[string]string{flow.Manual: "you start it", flow.Ask: "asks you first", flow.Auto: "starts on its own"}

// pickStep lists the workflow's steps with the cursor on the one that's next.
func (m *Model) pickStep(f flow.Flow, key, summary string) (tea.Model, tea.Cmd) {
	if len(f.Steps) == 1 {
		return m.runStep(f, 0, key, summary)
	}
	p := m.progress(f, key)
	var items []choice
	for i, g := range p.Stages[:len(f.Steps)] {
		items = append(items, choice{label: fmt.Sprintf("%d  %s", i+1, g.Step.Name), hint: stageText(g), search: g.Step.Name, value: i})
	}
	m.chooser = newChooser(f.Label+" for "+key, items, func(m *Model, ch choice) (tea.Model, tea.Cmd) {
		return m.runStep(f, ch.value.(int), key, summary)
	})
	if i, more := p.Next(); more {
		m.chooser.cur.pos = min(i, len(items)-1)
	}
	m.chooser.tab = func(m *Model, _ choice) {
		s, err := m.flowDB()
		if err == nil {
			err = s.SetCareful(f.ID, key, !m.flows.Careful(f.ID, key))
		}
		if err != nil {
			m.setFlash(err.Error(), true)
			return
		}
		m.loadFlows()
	}
	m.chooser.status = func(m *Model, _ choice) string {
		if m.flows.Careful(f.ID, key) {
			return "every step of this ticket asks first"
		}
		return "steps start as the workflow says"
	}
	return m, nil
}

// runStep goes to the step's session while it runs, else starts a new one.
func (m *Model) runStep(f flow.Flow, i int, key, summary string) (tea.Model, tea.Cmd) {
	p := m.progress(f, key)
	if g := p.Stages[i]; g.Run.Open() {
		if r, ok := m.sessionByID(g.Run.Session); ok && r.live() {
			return m.jumpTo(r)
		}
	}
	if dir := f.Dir; dir != "" || usableDir(p.LastDir(i)) {
		if dir == "" {
			dir = p.LastDir(i)
		}
		prof, err := f.ProfileIn(dir, m.store.Profiles)
		if err != nil {
			m.setFlash(err.Error(), true)
			return m, nil
		}
		return m, m.stepCmd(f, i, key, summary, dir, prof)
	}
	m.pickTicketRepo(key, f.Steps[i].Name+" "+key+" in", nil, func(m *Model, dir string, prof claude.Profile) (tea.Model, tea.Cmd) {
		if f.Profile != "" {
			var err error
			if prof, err = f.ProfileIn(dir, m.store.Profiles); err != nil {
				m.setFlash(err.Error(), true)
				return m, nil
			}
		}
		return m, m.stepCmd(f, i, key, summary, dir, prof)
	})
	return m, nil
}

func usableDir(dir string) bool {
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}

func (m *Model) stepCmd(f flow.Flow, i int, key, summary, dir string, p claude.Profile) tea.Cmd {
	s, err := m.flowDB()
	if err != nil {
		m.setFlash(err.Error(), true)
		return nil
	}
	start := flow.Start{Flow: f, Step: i, Ticket: key, Dir: dir, Profile: p, MyName: m.jira.MyName, By: flow.ByYou,
		Name: m.sessionTitle(f.Steps[i].Name, f.Steps[i].Name, key, summary)}
	atl, bg, links := m.atl, m.background, m.links
	return func() tea.Msg {
		start.Brief = "Jira (use the Atlassian MCP)"
		if atl != nil {
			if path, err := exportJiraBrief(atl, key, briefDir()); err == nil {
				start.Brief = path
			}
		}
		sp, err := s.Prepare(start)
		if err != nil {
			return flashMsg{err.Error(), true}
		}
		_ = links.SetTicket(sp.ID, key)
		return startMsg{sp, bg}
	}
}

// flowItems are the tickets whose workflow waits on you. taken are the sessions
// they speak for, which then need no item of their own.
func (m *Model) flowItems() (out []inboxItem, taken []string) {
	for _, f := range flow.All() {
		for _, key := range m.flows.Tickets(f.ID) {
			p := m.progress(f, key)
			text, since, ok := p.Pending()
			if is, known := m.ix.Issues[key]; !ok || known && is.Category == "done" {
				continue
			}
			g := p.At()
			if g.State != flow.Approve {
				taken = append(taken, g.Run.Session)
			}
			out = append(out, inboxItem{id: p.PendingID(), kind: kFlow, where: f.Label, who: "claude", text: oneLine(text), since: since, url: g.URL, ticket: key, flow: p})
		}
	}
	return out, taken
}

// openFlowItem goes to what the item is about: the session that asks or
// failed, the one whose result you approve, or the link the workflow gave.
func (m *Model) openFlowItem(it inboxItem) (tea.Model, tea.Cmd) {
	g := it.flow.At()
	if g.State == flow.Approve {
		g, _ = it.flow.Before()
	}
	if r, ok := m.sessionByID(g.Run.Session); ok {
		return m.jumpTo(r)
	}
	url := g.URL
	if url == "" && m.atl != nil {
		url = m.atl.IssueURL(it.ticket)
	}
	if url == "" {
		m.setFlash("the session isn't around any more", true)
		return m, nil
	}
	return m, openURL(url)
}

// claudeForFlow approves a step, tries a failed one again or answers a question.
func (m *Model) claudeForFlow(it inboxItem) (tea.Model, tea.Cmd) {
	p := it.flow
	i, _ := p.Next()
	g := p.Stages[i]
	if g.State != flow.Waiting {
		if i >= len(p.Flow.Steps) {
			return m.openFlowItem(it) // a step only the status command knows
		}
		return m.runStep(p.Flow, i, it.ticket, "")
	}
	if _, ok := m.sessionByID(g.Run.Session); ok {
		return m.openFlowItem(it)
	}
	prompt := fmt.Sprintf("The workflow %q asks about %s, at its step %q:\n\n> %s\n\n", p.Flow.Label, it.ticket, g.Step.Name, strings.ReplaceAll(g.Run.Text, "\n", "\n> "))
	if g.URL != "" {
		prompt += "It's about " + g.URL + ". "
	}
	prompt += "Look into what's needed to answer, starting from this directory and the Jira issue, and draft my answer. Don't change any files, post anything or answer it for me; show me the draft."
	answer := func(m *Model, dir string, prof claude.Profile) (tea.Model, tea.Cmd) {
		sp, id := launch.New(dir, prof, m.sessionTitle("reply", "answer", it.ticket, ""), prompt)
		sp.Kind = "reply"
		_ = m.links.SetTicket(id, it.ticket)
		return m.start(sp)
	}
	if d := p.Flow.Dir; d != "" {
		return answer(m, d, launch.ProfileFor(d, m.store.Profiles))
	}
	m.pickTicketRepo(it.ticket, "answer on "+it.ticket+" in", nil, answer)
	return m, nil
}

var stageGlyph = map[string]string{flow.Done: "✓", flow.Running: "●", flow.Waiting: "◆", flow.Approve: "◆", flow.Failed: "✗", flow.Todo: "○", flow.Skipped: "·", flow.Elsewhere: "⧗"}

func stageStyle(state string) lipgloss.Style {
	switch state {
	case flow.Done:
		return lipgloss.NewStyle().Foreground(green)
	case flow.Running:
		return lipgloss.NewStyle().Foreground(blue)
	case flow.Waiting, flow.Approve:
		return lipgloss.NewStyle().Foreground(yellow)
	case flow.Failed:
		return lipgloss.NewStyle().Foreground(red)
	}
	return sDim
}

// flowLine is the ticket's steps on one line.
func flowLine(p flow.Progress) string {
	var out []string
	for _, g := range p.Stages {
		out = append(out, stageStyle(g.State).Render(stageGlyph[g.State]+" "+g.Step.Name))
	}
	return strings.Join(out, sDim.Render("  ─  "))
}

func (m *Model) sessionByID(id string) (row, bool) {
	for _, r := range m.sessions {
		if id != "" && r.ID == id {
			return r, true
		}
	}
	return row{}, false
}

// stepStarted follows up on launching a workflow step's session.
func (m *Model) stepStarted(sp launch.Spec, err error) {
	if sp.Run == 0 {
		return
	}
	if s, e := m.flowDB(); e == nil && err != nil {
		_ = s.Set(sp.Run, flow.Failed, "couldn't start: "+err.Error())
	}
	m.loadFlows()
}

// CtlFlow is `claudia ctl flow`.
type CtlFlow struct {
	Paused  bool            `json:"paused"`
	Tickets []CtlFlowTicket `json:"tickets"`
}

type CtlFlowTicket struct {
	Flow   string         `json:"workflow"`
	Ticket string         `json:"ticket"`
	Steps  []CtlFlowStage `json:"steps"`
}

type CtlFlowStage struct {
	Name    string `json:"name"`
	State   string `json:"state"`
	Text    string `json:"text,omitempty"`
	Session string `json:"session,omitempty"`
}

func (m *Model) CtlFlows() CtlFlow {
	out := CtlFlow{Paused: m.flows.Paused(), Tickets: []CtlFlowTicket{}}
	for _, f := range flow.All() {
		for _, key := range m.flows.Tickets(f.ID) {
			t := CtlFlowTicket{Flow: f.Label, Ticket: key}
			for _, g := range m.progress(f, key).Stages {
				t.Steps = append(t.Steps, CtlFlowStage{g.Step.Name, g.State, g.Run.Text, g.Run.Session})
			}
			out.Tickets = append(out.Tickets, t)
		}
	}
	return out
}

// PauseFlows holds or lets go of automatic starts; what runs carries on.
func PauseFlows(on bool) error {
	s, err := openFlows()
	if err != nil {
		return err
	}
	defer s.Close()
	return s.SetPaused(on)
}

// ReportStep is `claudia ctl step`: the session of a step says how it went.
func ReportStep(state, text string) error {
	states := map[string]string{"done": flow.Done, "ask": flow.Waiting, "failed": flow.Failed}
	st, ok := states[state]
	if !ok {
		return fmt.Errorf("a step is done, ask or failed, not %q", state)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("say it in a line: claudia ctl step %s \"…\"", state)
	}
	s, err := openFlows()
	if err != nil {
		return err
	}
	defer s.Close()
	id, _ := strconv.ParseInt(os.Getenv(launch.RunEnv), 10, 64)
	if id == 0 {
		// A session resumed later has lost the variable.
		if r, ok := Headless().CurrentSession(); ok {
			if run, ok := s.BySession(r.ID); ok {
				id = run.ID
			}
		}
	}
	if id == 0 {
		return errors.New("this session isn't a step of a workflow")
	}
	return s.Set(id, st, text)
}
