package ui

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/MartyJRE/claudia/internal/claude"
	"github.com/MartyJRE/claudia/internal/launch"
	"github.com/MartyJRE/claudia/internal/state"
	"github.com/MartyJRE/claudia/internal/tmux"
)

// launchSetup puts the caller in session "parent" in pane %5, with tmux and
// claudia running, and captures what would be started.
func launchSetup(t *testing.T) *[]launch.Spec {
	t.Helper()
	isolateShell(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv(launch.LaunchedByEnv, "")
	t.Setenv("TMUX_PANE", "%5")
	fakeSessions(t, []claude.Session{{ID: "parent", Live: &claude.Live{PID: 10, Cwd: "/code/messaging"}}},
		map[int]tmux.Pane{10: {ID: "%5", Session: "messaging", Window: "1"}}, nil)
	fake(t, &tmuxRunning, func() bool { return true })
	fake(t, &hasTmuxSession, func(s string) bool { return s == tmux.Home })
	var started []launch.Spec
	fake(t, &startSession, func(sp launch.Spec) (string, error) {
		started = append(started, sp)
		return "claudia-dev:4", nil
	})
	return &started
}

func TestLaunchFull(t *testing.T) {
	started := launchSetup(t)
	dir := t.TempDir()
	prompt := "Fix the \"teams\" thing in `claudia`.\nIt's here: $HOME and 'quotes'\n```go\nx := `y`\n```\n"
	out, err := Launch(LaunchOpts{Dir: dir, Name: "claudia: mentions", Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	if len(*started) != 1 {
		t.Fatalf("started %d", len(*started))
	}
	sp := (*started)[0]
	if got := sp.Args[len(sp.Args)-1]; got != prompt {
		t.Errorf("the prompt arrives as is: %q", got)
	}
	if sp.Dir != dir || sp.Name != "claudia: mentions" || sp.Kind != "launched" || sp.ID != out.SessionID || sp.Color == "" {
		t.Errorf("spec %+v", sp)
	}
	for _, a := range sp.Args {
		if strings.Contains(a, "--permission-mode") || strings.Contains(a, "dangerously") || a == "--allowedTools" {
			t.Errorf("no permission flags: %q", sp.Args)
		}
	}
	if i := slices.Index(sp.Args, "--append-system-prompt"); i < 0 || !strings.Contains(sp.Args[i+1], `another Claude session, "parent" (parent)`) ||
		!strings.Contains(sp.Args[i+1], "ctl here") {
		t.Errorf("the system prompt says who launched it, next to the usual hint: %q", sp.Args)
	}
	if !slices.Contains(sp.Env, launch.LaunchedByEnv+"=parent") {
		t.Errorf("env %v", sp.Env)
	}
	b, _ := json.Marshal(out)
	want := `{"session_id":"` + out.SessionID + `","name":"claudia: mentions","dir":"` + dir + `","profile":"` + sp.Profile.Name + `","tmux_target":"claudia-dev:4","launched_by":"parent"}`
	if string(b) != want {
		t.Errorf("json %s\nwant %s", b, want)
	}
	launched := map[string]string{}
	if state.Load(launchedFile, &launched); launched[out.SessionID] != "parent" {
		t.Errorf("recorded %v", launched)
	}

	// The launched session, resumed without the variable, still can't launch.
	t.Setenv("TMUX_PANE", "%6")
	fakeSessions(t, []claude.Session{{ID: out.SessionID, Live: &claude.Live{PID: 11, Cwd: dir}}},
		map[int]tmux.Pane{11: {ID: "%6", Session: "claudia-dev", Window: "4"}}, nil)
	if _, err := Launch(LaunchOpts{Dir: dir}); err == nil || !strings.Contains(err.Error(), "can't launch more") {
		t.Errorf("nested launch by record: %v", err)
	}
	t.Setenv("TMUX_PANE", "%5")
	t.Setenv(launch.LaunchedByEnv, "parent")
	if _, err := Launch(LaunchOpts{Dir: dir}); err == nil || !strings.Contains(err.Error(), "can't launch more") {
		t.Errorf("nested launch by env: %v", err)
	}
	if len(*started) != 1 {
		t.Error("nothing more started")
	}
}

func TestLaunchFailuresFull(t *testing.T) {
	started := launchSetup(t)
	dir := t.TempDir()
	if _, err := Launch(LaunchOpts{Dir: dir + "/nope"}); err == nil || !strings.Contains(err.Error(), "no directory") {
		t.Errorf("missing dir: %v", err)
	}
	fake(t, &hasTmuxSession, func(string) bool { return false })
	if _, err := Launch(LaunchOpts{Dir: dir}); err == nil || !strings.Contains(err.Error(), "claudia isn't running") {
		t.Errorf("no claudia: %v", err)
	}
	fake(t, &tmuxRunning, func() bool { return false })
	if _, err := Launch(LaunchOpts{Dir: dir}); err == nil || !strings.Contains(err.Error(), "tmux isn't running") {
		t.Errorf("no tmux: %v", err)
	}
	if len(*started) != 0 {
		t.Error("nothing started")
	}

	fake(t, &tmuxRunning, func() bool { return true })
	fake(t, &hasTmuxSession, func(string) bool { return true })
	fake(t, &startSession, func(launch.Spec) (string, error) { return "", errors.New("tmux said no") })
	if _, err := Launch(LaunchOpts{Dir: dir}); err == nil || err.Error() != "tmux said no" {
		t.Errorf("start failing: %v", err)
	}
	launched := map[string]string{}
	if state.Load(launchedFile, &launched); len(launched) != 0 {
		t.Errorf("a failed start leaves no record: %v", launched)
	}

	// From a plain shell: no parent, but the new session still can't launch more.
	t.Setenv("TMUX_PANE", "")
	var sp launch.Spec
	fake(t, &startSession, func(s launch.Spec) (string, error) { sp = s; return "x:1", nil })
	fake(t, &switchClient, func(target string) error {
		if target != "x:1" {
			t.Errorf("switch to %s", target)
		}
		return nil
	})
	out, err := Launch(LaunchOpts{Dir: dir, Go: true})
	if err != nil || out.LaunchedBy != "" || out.Name != dir[strings.LastIndex(dir, "/")+1:] || !slices.Contains(sp.Env, launch.LaunchedByEnv+"=shell") {
		t.Errorf("from a shell: %+v %v %v", out, err, sp.Env)
	}
	if i := slices.Index(sp.Args, "--append-system-prompt"); strings.Contains(sp.Args[i+1], "another Claude session") || sp.Args[len(sp.Args)-1] == "" {
		t.Errorf("no handover note and no empty prompt: %q", sp.Args)
	}
}

func TestReportFull(t *testing.T) {
	launchSetup(t)
	dir := t.TempDir()
	out, err := Launch(LaunchOpts{Dir: dir, Name: "claudia: mentions", Prompt: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	if err := Report("done"); err == nil || !strings.Contains(err.Error(), "wasn't started with `ctl launch`") {
		t.Errorf("the parent has no one to report to: %v", err)
	}

	parent := claude.Session{ID: "parent", Live: &claude.Live{PID: 10, Cwd: "/code/messaging"}}
	child := claude.Session{ID: out.SessionID, Live: &claude.Live{PID: 11, Cwd: dir}}
	panes := map[int]tmux.Pane{10: {ID: "%5", Session: "messaging", Window: "1", Index: "0"}, 11: {ID: "%6", Session: "claudia-dev", Window: "4", Index: "0"}}
	fakeSessions(t, []claude.Session{parent, child}, panes, nil)
	t.Setenv("TMUX_PANE", "%6")
	if err := Report("  "); err == nil || !strings.Contains(err.Error(), "say it in a line") {
		t.Errorf("empty report: %v", err)
	}
	if err := Report("first try"); err != nil {
		t.Fatal(err)
	}
	if err := Report("MR !12 is up, @channel mentions work"); err != nil {
		t.Fatal(err)
	}
	var reps []report
	if state.Load(reportsFile, &reps); len(reps) != 1 || reps[0].To != "parent" || reps[0].From != out.SessionID || reps[0].Text != "MR !12 is up, @channel mentions work" {
		t.Errorf("the latest report per session: %+v", reps)
	}

	t.Setenv("TMUX_PANE", "%5")
	m := Headless()
	h := m.CtlHere(m.sessions[0])
	if len(h.Items) != 1 || h.Items[0].Kind != "report" || h.Items[0].Text != "MR !12 is up, @channel mentions work" {
		t.Errorf("the parent's here shows the report: %+v", h.Items)
	}
	if h := m.CtlHere(m.sessions[1]); len(h.Items) != 0 {
		t.Errorf("not the child's: %+v", h.Items)
	}

	// A session launched from a shell reports to no session, but still to the inbox.
	fakeSessions(t, []claude.Session{{ID: "loner", Live: &claude.Live{PID: 12, Cwd: dir}}}, map[int]tmux.Pane{12: {ID: "%7"}}, nil)
	t.Setenv("TMUX_PANE", "%7")
	t.Setenv(launch.LaunchedByEnv, "shell")
	if err := Report("done too"); err != nil {
		t.Fatal(err)
	}
	if state.Load(reportsFile, &reps); len(reps) != 2 || reps[1].To != "" {
		t.Errorf("from a shell: %+v", reps)
	}
}

func TestReportInboxShell(t *testing.T) {
	m := newModelShell(t)
	parent := m.sessions[0]
	parent.pane = &tmux.Pane{ID: "%5", Session: "messaging", Window: "1", Index: "0"}
	m.sessions[0] = parent
	state.Save(reportsFile, []report{{From: "gone", FromName: "claudia: mentions", To: parent.ID, Text: "MR !12 is up\nall green", At: parent.LastActive()}})
	m.checkReports()
	var it inboxItem
	for _, x := range m.inbox() {
		if x.kind == kReport {
			it = x
		}
	}
	if it.where != "claudia: mentions" || it.text != "MR !12 is up all green" || it.sess.ID != parent.ID {
		t.Fatalf("item %+v", it)
	}
	m.filter.SetValue("all green")
	m.refilter()
	if d := m.detailInbox(); !strings.Contains(d, "all green") || !strings.Contains(d, "for: ") {
		t.Errorf("detail %q", d)
	}
	before := m.reportsAt
	m.checkReports()
	if !m.reportsAt.Equal(before) {
		t.Error("an unchanged file isn't read again")
	}
	if r, ok := m.openReport(it); !ok || r.ID != parent.ID {
		t.Errorf("opens the session that launched it: %v %v", r.ID, ok)
	}
	it.rep.To = "nobody"
	if _, ok := m.openReport(it); ok {
		t.Error("neither session runs")
	}
}
