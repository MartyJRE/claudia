package ui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MartyJRE/claudia/internal/atlassian"
	"github.com/MartyJRE/claudia/internal/flow"
	"github.com/MartyJRE/claudia/internal/launch"
	"github.com/MartyJRE/claudia/internal/repos"
)

const hotTubShell = `{"label": "Hot tub", "match": {"labels": ["hot-tub"]}, "steps": [
	{"name": "analyse", "prompt": "/analyse {key}", "posts": "never"},
	{"name": "implement", "start": "ask", "prompt": "/implement {key}"},
	{"name": "db check", "start": "auto", "when": {"labels": ["db"]}, "prompt": "check {key}"},
	{"name": "test plan", "start": "auto", "prompt": "plan {key}"}]}`

// plugShell drops workflow files in and gives ABC-1 the hot-tub label.
func plugShell(t *testing.T, m *Model, files map[string]string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	_ = os.MkdirAll(flow.Dir(), 0o755)
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(flow.Dir(), name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m.jira.Sprint[0].Labels = []string{"hot-tub"}
	m.reindex()
	m.checkFlows()
	t.Cleanup(func() {
		if m.flowStore != nil {
			m.flowStore.Close()
		}
		_ = os.RemoveAll(flow.Dir())
		_, _ = flow.Reload()
	})
}

func labelsShell(m *Model) string {
	var out []string
	for _, c := range m.chooser.shown {
		out = append(out, c.label+" ["+c.hint+"]")
	}
	return strings.Join(out, "\n")
}

func TestFlowInTicketChooserShell(t *testing.T) {
	m := newModelShell(t)
	m.claudeForTicket("ABC-3", "")
	before := labelsShell(m)
	plugShell(t, m, map[string]string{"hot.json": hotTubShell})
	m.claudeForTicket("ABC-3", "")
	if got := labelsShell(m); got != before {
		t.Errorf("a ticket no workflow fits: %s", got)
	}
	m.sessions = nil
	m.reindex()
	m.claudeForTicket("ABC-1", "")
	if got := labelsShell(m); !strings.Contains(got, "Hot tub: analyse [workflow, step 1 of 4]") {
		t.Errorf("offered: %s", got)
	}
	if c, _ := m.chooser.selected(); strings.HasPrefix(c.label, "Hot tub") {
		t.Error("a workflow is never preselected before it's started")
	}
}

func TestFlowStepsShell(t *testing.T) {
	m := newModelShell(t)
	plugShell(t, m, map[string]string{"hot.json": hotTubShell})
	m.sessions = nil
	m.reindex()
	m.atlErr = errors.New("no token")
	m.jira.MyName = "Maya Lin"
	dir := t.TempDir()
	m.repos = []repos.Repo{{Dir: dir, Branch: "feat/ABC-1/export"}}
	var started []launch.Spec
	fake(t, &startSession, func(sp launch.Spec) (string, error) {
		started = append(started, sp)
		return "work:1", nil
	})
	fake(t, &switchClient, func(string) error { return nil })
	f, _ := flow.Get("hot")

	m.pickStep(f, "ABC-1", "")
	if c, _ := m.chooser.selected(); c.value != 0 || c.hint != "you start it" {
		t.Errorf("the first step is next: %+v", c)
	}
	pressShell(m, "enter")
	if m.chooser == nil || m.chooser.title != "analyse ABC-1 in" {
		t.Fatal("without a dir it asks for the repo")
	}
	m.Update(pressShell(m, "enter")())
	if len(started) != 1 || started[0].Dir != dir || started[0].Name != "analyse: Payments export" || started[0].Kind != "flow" {
		t.Fatalf("started %+v", started)
	}
	if m.flows.Runs[0].State != flow.Running || m.flows.Runs[0].By != flow.ByYou {
		t.Errorf("run %+v", m.flows.Runs)
	}

	t.Setenv(launch.RunEnv, strconv.FormatInt(started[0].Run, 10))
	if err := ReportStep("done", "plan ready"); err != nil {
		t.Fatal(err)
	}
	m.loadFlows()
	m.claudeForTicket("ABC-1", "")
	if c, _ := m.chooser.selected(); c.label != "Hot tub: implement" || c.hint != "step 2 of 4 · waits for your OK" {
		t.Errorf("under way, its next step is preselected: %+v", c)
	}
	pressShell(m, "enter")
	if got := labelsShell(m); !strings.Contains(got, "analyse [done: plan ready]") || !strings.Contains(got, "db check [skipped on this ticket]") {
		t.Errorf("steps: %s", got)
	}
	if st := m.chooser.status(m, choice{}); st != "steps start as the workflow says" {
		t.Error(st)
	}
	pressShell(m, "tab")
	if st := m.chooser.status(m, choice{}); st != "every step of this ticket asks first" {
		t.Error(st)
	}
	fake(t, &startSession, func(launch.Spec) (string, error) { return "", errors.New("no tmux") })
	m.Update(pressShell(m, "enter")())
	if g := m.progress(f, "ABC-1").At(); g.Step.Name != "implement" || g.State != flow.Failed || !strings.Contains(g.Run.Text, "no tmux") || g.Run.Dir != dir {
		t.Errorf("a step that can't start failed, in the dir of the one before: %+v", g)
	}
}

func TestFlowRunStepShell(t *testing.T) {
	m := newModelShell(t)
	dir := t.TempDir()
	plugShell(t, m, map[string]string{
		"one.json": `{"label": "One", "dir": "` + dir + `", "steps": [{"name": "go", "prompt": "go {key}"}]}`,
		"bot.json": `{"label": "Bot", "dir": "` + dir + `", "profile": "nobody", "steps": [{"name": "go", "prompt": "go {key}"}]}`,
	})
	bot, _ := flow.Get("bot")
	if m.pickStep(bot, "ABC-2", ""); !strings.Contains(m.flash, `no Claude profile named "nobody"`) {
		t.Errorf("flash %q", m.flash)
	}
	one, _ := flow.Get("one")
	_, cmd := m.pickStep(one, "ABC-2", "")
	if cmd == nil || m.chooser != nil {
		t.Fatal("a single step in a fixed dir just starts")
	}
	msg := cmd().(startMsg)
	m.loadFlows()
	// Its session is there by now: going to the step goes to it.
	m.sessions[1].ID, m.sessions[1].Session.Live.SessionID = msg.sp.ID, msg.sp.ID
	m.reindex()
	if _, cmd := m.pickStep(one, "ABC-2", ""); cmd != nil {
		if _, ok := cmd().(startMsg); ok {
			t.Error("a running step isn't started twice")
		}
	}
	if m.loadFlows(); len(m.flows.Runs) != 1 {
		t.Errorf("runs %+v", m.flows.Runs)
	}
	fake(t, &openFlows, func() (*flow.Store, error) { return nil, errors.New("locked") })
	m.flowStore.Close()
	m.flowStore = nil
	m.runStep(one, 0, "ABC-9", "")
	if m.flash != "locked" {
		t.Errorf("flash %q", m.flash)
	}
	if err := ReportStep("done", "x"); err == nil {
		t.Error("reported without a database")
	}
}

func TestFlowMistakeFlashesShell(t *testing.T) {
	m := newModelShell(t)
	plugShell(t, m, map[string]string{"bad.json": `{"label": 1}`})
	if !m.flashErr || !strings.Contains(m.flash, "bad.json") {
		t.Errorf("flash %q", m.flash)
	}
}

func TestReportStepShell(t *testing.T) {
	isolateShell(t)
	t.Setenv(launch.RunEnv, "")
	for _, c := range [][3]string{{"finished", "x", "done, ask or failed"}, {"ask", " ", "say it in a line"}, {"done", "x", "isn't a step"}} {
		if err := ReportStep(c[0], c[1]); err == nil || !strings.Contains(err.Error(), c[2]) {
			t.Errorf("%v: %v", c, err)
		}
	}
}

func flowItemShell(t *testing.T, m *Model) inboxItem {
	t.Helper()
	for _, it := range m.vis.inbox {
		if it.kind == kFlow {
			return it
		}
	}
	t.Fatal("no workflow item in the inbox")
	return inboxItem{}
}

func TestFlowInboxShell(t *testing.T) {
	m := newModelShell(t)
	plugShell(t, m, map[string]string{"hot.json": hotTubShell})
	dir := t.TempDir()
	s, _ := m.flowDB()
	sid := m.sessions[0].ID // it waits on a prompt, so it has an item of its own
	r, _ := s.Start(flow.Run{Ticket: "ABC-1", Flow: "hot", Step: "analyse", Session: sid, Dir: dir})
	_ = s.Set(r.ID, flow.Waiting, "A or\nB?")
	m.checkFlows()
	it := flowItemShell(t, m)
	if it.text != "analyse asks: A or B?" || it.ticket != "ABC-1" || it.where != "Hot tub" {
		t.Errorf("%+v", it)
	}
	for _, o := range m.vis.inbox {
		if o.kind == kClaude && o.sess.ID == sid {
			t.Error("the asking session is listed twice")
		}
	}
	if c := m.CtlInbox(sid); !strings.Contains(func() string {
		var ks []string
		for _, x := range c {
			if x.ThisSession {
				ks = append(ks, x.Kind)
			}
		}
		return strings.Join(ks, " ")
	}(), "flow") {
		t.Errorf("ctl inbox: %+v", c)
	}
	var went []string
	fake(t, &switchClient, func(target string) error { went = append(went, target); return nil })
	t.Setenv("TMUX", "x")
	m.openFlowItem(it)
	m.claudeForFlow(it)
	if strings.Join(went, " ") != "work:3.0 work:3.0" {
		t.Errorf("a question is answered in its session: %v", went)
	}

	m.dismissed.toggle(it.id)
	m.refilter()
	for _, o := range m.vis.inbox {
		if o.kind == kFlow {
			t.Error("snoozed")
		}
	}
	_ = s.Set(r.ID, flow.Done, "plan ready")
	m.checkFlows()
	it = flowItemShell(t, m)
	if it.text != "start implement? analyse: plan ready" {
		t.Errorf("%q", it.text)
	}
	m.switchView(vInbox)
	m.cur[vInbox].pos = slices.IndexFunc(m.vis.inboxRows, func(r lrow) bool { return !r.header() && m.vis.inbox[r.item].kind == kFlow })
	containsAllShell(t, "detail", screenShell(m), "✓ analyse", "◆ implement", "· db check", "○ test plan")
	var started []launch.Spec
	fake(t, &startSession, func(sp launch.Spec) (string, error) { started = append(started, sp); return "work:9", nil })
	m.Update(pressShell(m, "c")())
	if len(started) != 1 || started[0].Dir != dir || !strings.HasPrefix(started[0].Name, "implement") {
		t.Errorf("c approves: %+v", started)
	}
	m.jira.Sprint[0].Category = "done"
	_ = s.Set(started[0].Run, flow.Failed, "x")
	m.reindex()
	m.checkFlows()
	for _, o := range m.vis.inbox {
		if o.kind == kFlow {
			t.Error("a closed ticket needs nothing")
		}
	}
}

func TestFlowReportedInboxShell(t *testing.T) {
	m := newModelShell(t)
	dir := t.TempDir()
	plugShell(t, m, map[string]string{"fac.json": `{"label": "Factory", "dir": "` + dir + `", "status": ["x"]}`})
	m.flows.Report = []flow.Reported{{Flow: "fac", Ticket: "ABC-1", Step: "gate", State: flow.Waiting, Ask: "approve?", URL: "https://gate"}}
	m.refilter()
	it := flowItemShell(t, m)
	var started []launch.Spec
	fake(t, &startSession, func(sp launch.Spec) (string, error) { started = append(started, sp); return "work:9", nil })
	m.claudeForFlow(it)
	if len(started) != 1 || started[0].Dir != dir || !strings.Contains(started[0].Args[len(started[0].Args)-1], "> approve?") {
		t.Errorf("a factory's question gets a drafted answer: %+v", started)
	}
	if _, cmd := m.openFlowItem(it); cmd == nil {
		t.Error("enter opens its link")
	}
	it.flow.Stages[0].URL = ""
	if m.openFlowItem(it); !strings.Contains(m.flash, "isn't around") {
		t.Errorf("flash %q", m.flash)
	}
	m.flows.Report[0].Who = "Michal"
	m.refilter()
	if slices.ContainsFunc(m.vis.inbox, func(it inboxItem) bool { return it.kind == kFlow }) {
		t.Error("a question to someone else is in my inbox")
	}
	m.width, m.height = 200, 50
	m.switchView(vFlows)
	containsAllShell(t, "flows", screenShell(m), "gate waits", "waits for Michal: approve?", "0 waiting on you")
	m.flows.Report[0].Who = ""
	m.flows.Report[0].State = flow.Failed
	m.refilter()
	if _, cmd := m.claudeForFlow(flowItemShell(t, m)); cmd == nil {
		t.Error("a step claudia can't start opens instead")
	}
}

func TestCtlFlowsShell(t *testing.T) {
	m := newModelShell(t)
	plugShell(t, m, map[string]string{"hot.json": hotTubShell})
	if got := m.CtlFlows(); got.Paused || got.Tickets == nil || len(got.Tickets) != 0 {
		t.Errorf("%+v", got)
	}
	s, _ := m.flowDB()
	r, _ := s.Start(flow.Run{Ticket: "ABC-1", Flow: "hot", Step: "analyse", Session: "s1"})
	_ = s.Set(r.ID, flow.Done, "ok")
	if err := PauseFlows(true); err != nil {
		t.Fatal(err)
	}
	m.checkFlows()
	got := m.CtlFlows()
	if !got.Paused || got.Tickets[0].Steps[0] != (CtlFlowStage{"analyse", "done", "ok", "s1"}) || got.Tickets[0].Steps[1].State != "approve" {
		t.Errorf("%+v", got)
	}
	containsAllShell(t, "header", screenShell(m), "flows paused")
	fake(t, &openFlows, func() (*flow.Store, error) { return nil, errors.New("locked") })
	if PauseFlows(false) == nil {
		t.Error("paused without a database")
	}
}

func TestFetchJiraForFlowsShell(t *testing.T) {
	m := newModelShell(t)
	plugShell(t, m, map[string]string{"hot.json": strings.Replace(hotTubShell, `"label"`, `"queue": "labels = x", "label"`, 1)})
	if !m.fetchedAt[srcJira].IsZero() {
		t.Error("a workflow plugged in asks Jira for its queue")
	}
	m.atl = &atlassian.Client{}
	fake(t, &fetchJira, func(*atlassian.Client) (atlassian.JiraSnapshot, error) { return jiraSnapshotShell(), nil })
	fake(t, &addFlows, func(_ *atlassian.Client, s *atlassian.JiraSnapshot, queues map[string]string, _ []string) error {
		s.Queues = map[string][]atlassian.Issue{"hot": {{Key: "ABC-7", Summary: queues["hot"]}}}
		return errors.New("a lookup failed")
	})
	f := m.fetch(srcJira)().(fetched)
	m.applyFetched(f)
	m.reindex()
	if f.err != nil || m.ix.Issues["ABC-7"].Summary != "labels = x" {
		t.Errorf("%+v", f)
	}
}
