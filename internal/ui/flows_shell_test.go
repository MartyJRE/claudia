package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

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
