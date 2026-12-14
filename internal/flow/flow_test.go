package flow

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MartyJRE/claudia/internal/claude"
	"github.com/MartyJRE/claudia/internal/launch"
)

func setup(t *testing.T, files map[string]string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("HOME", dir)
	mu.Lock()
	seen, flows, untold = nil, nil, nil
	mu.Unlock()
	for name, body := range files {
		drop(t, name, body)
	}
}

func drop(t *testing.T, name, body string) {
	t.Helper()
	if err := os.MkdirAll(Dir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(Dir(), name), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

const hotTub = `{"label": "Hot tub", "match": {"labels": ["hot-tub"]}, "steps": [
	{"name": "analyse", "prompt": "/analyse {key} {brief}", "posts": "never"},
	{"name": "implement", "start": "ask", "prompt": "/implement {key}"},
	{"name": "db check", "start": "auto", "when": {"labels": ["db"]}, "prompt": "check"},
	{"name": "test plan", "start": "auto", "posts": "auto", "prompt": "plan"}]}`

func TestLoad(t *testing.T) {
	setup(t, nil)
	if len(All()) != 0 {
		t.Fatal("workflows out of nowhere")
	}
	if changed, err := Reload(); changed || err != nil {
		t.Errorf("an empty dir isn't a change: %v %v", changed, err)
	}
	drop(t, "b.json", hotTub)
	drop(t, "a.json", `{"label": "Factory", "dir": "~/factory", "launcher": ["scripts/start.sh", "bot-1"], "status": ["factory-status"], "max_usage": 50, "max_running": 0}`)
	drop(t, "factory-status", "#!/bin/sh\n")
	if changed, err := Reload(); !changed || err != nil {
		t.Fatalf("%v %v", changed, err)
	}
	all := All()
	if len(all) != 2 || all[0].Label != "Factory" || all[1].ID != "b" {
		t.Fatalf("%+v", all)
	}
	home, _ := os.UserHomeDir()
	f := all[0]
	if f.Dir != home+"/factory" || f.Launcher[0] != home+"/factory/scripts/start.sh" || f.Launcher[1] != "bot-1" || f.Status[0] != filepath.Join(Dir(), "factory-status") {
		t.Errorf("paths: %+v", f)
	}
	if f.Running() != 0 || f.Usage() != 50 || all[1].Running() != 1 || all[1].Usage() != 80 {
		t.Error("limits")
	}
	if s := all[1].Steps; s[0].Start != Manual || s[1].Posts != Ask {
		t.Errorf("defaults: %+v", s)
	}
	if _, ok := Get("a"); !ok {
		t.Error("Get")
	}
	if _, ok := Get("zz"); ok {
		t.Error("Get finds what isn't there")
	}
	os.Remove(filepath.Join(Dir(), "a.json"))
	if changed, _ := Reload(); !changed || len(All()) != 1 {
		t.Error("a deleted file unplugs its workflow")
	}
}

func TestMistakes(t *testing.T) {
	for body, want := range map[string]string{
		`{`:              "unexpected",
		`{"labl": "x"}`:  "unknown field",
		`{"queue": "x"}`: "label is missing",
		`{"label": "x"}`: "needs steps",
		`{"label": "x", "steps": [{"name": "a"}]}`:                                              "a name and a prompt",
		`{"label": "x", "steps": [{"name": "a", "prompt": "p"}, {"name": "a", "prompt": "p"}]}`: "two steps",
		`{"label": "x", "steps": [{"name": "a", "prompt": "p", "start": "soon"}]}`:              "start is",
		`{"label": "x", "steps": [{"name": "a", "prompt": "p", "posts": "maybe"}]}`:             "posts is",
		`{"label": "x", "dir": "factory", "steps": [{"name": "a", "prompt": "p"}]}`:             "dir must",
		`{"label": "x", "mark": 3, "steps": [{"name": "a", "prompt": "p"}]}`:                    "mark is",
	} {
		setup(t, map[string]string{"bad.json": body, "good.json": hotTub})
		if n := len(All()); n != 1 {
			t.Errorf("%s: %d workflows, want the good one", body, n)
		}
		_, err := Reload()
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "bad.json") {
			t.Errorf("%s: %v", body, err)
		}
		if _, err := Reload(); err != nil {
			t.Errorf("told twice: %v", err)
		}
	}
}

func TestMatch(t *testing.T) {
	tk := Ticket{Key: "ABC-1", Type: "Story", Status: "To Do", Labels: []string{"Hot-Tub", "x"}, Known: true}
	for _, c := range []struct {
		m    *Match
		want bool
	}{
		{nil, true},
		{&Match{}, true},
		{&Match{Labels: []string{"hot-tub"}}, true},
		{&Match{Labels: []string{"db", "x"}}, true},
		{&Match{Labels: []string{"db"}}, false},
		{&Match{Labels: []string{"x"}, Types: []string{"Bug"}}, false},
		{&Match{Types: []string{"story"}, Statuses: []string{"to do"}}, true},
	} {
		if got := c.m.Has(tk); got != c.want {
			t.Errorf("%+v: %v", c.m, got)
		}
	}
	if (&Match{}).Has(Ticket{Key: "ABC-1"}) {
		t.Error("a ticket claudia hasn't read matches nothing in particular")
	}
}

func states(p Progress) string {
	var out []string
	for _, g := range p.Stages {
		out = append(out, g.State)
	}
	return strings.Join(out, " ")
}

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestProgress(t *testing.T) {
	setup(t, map[string]string{"hot.json": hotTub})
	s, f := open(t), All()[0]
	tk := Ticket{Key: "ABC-1", Known: true}
	run := func(step string) Run {
		t.Helper()
		time.Sleep(2 * time.Millisecond) // runs are told apart by the millisecond
		r, err := s.Start(Run{Ticket: "ABC-1", Flow: "hot", Step: step, Session: "s-" + step, Dir: "/code/" + step, By: ByYou})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	want := func(what, st string) Progress {
		t.Helper()
		p := s.State().Progress(f, tk)
		if got := states(p); got != st {
			t.Errorf("%s: %s, want %s", what, got, st)
		}
		return p
	}
	if p := want("untouched", "todo todo skipped todo"); p.Started() || p.NeedsYou() || p.Finished() {
		t.Error("nothing ran yet")
	}
	a := run("analyse")
	want("running", "running todo skipped todo")
	_ = s.Set(a.ID, Waiting, "which one?")
	if p := want("asks", "waiting todo skipped todo"); !p.NeedsYou() || p.At().Run.Text != "which one?" {
		t.Error("a question needs you")
	}
	_ = s.Set(a.ID, Done, "plan ready")
	p := want("asks before implement", "done approve skipped todo")
	if i, _ := p.Next(); i != 1 || !p.NeedsYou() || p.LastDir(1) != "/code/analyse" {
		t.Errorf("next %d, dir %q", i, p.LastDir(1))
	}
	b := run("implement")
	_ = s.Set(b.ID, Done, "")
	want("an automatic step is just next", "done done skipped todo")
	_ = s.SetCareful("hot", "ABC-1", true)
	want("unless the ticket is to ask at every step", "done done skipped approve")
	_ = s.SetCareful("hot", "ABC-1", false)
	_ = s.Set(run("test plan").ID, Done, "")
	if p := want("all done", "done done skipped done"); !p.Finished() || p.NeedsYou() || p.At().Step.Name != "test plan" {
		t.Error("finished")
	}
	run("analyse")
	p = want("run again, the rest counts as not done", "running todo skipped todo")
	if p.Stages[0].Run.Round != 2 || p.Stages[1].Round != 1 {
		t.Errorf("rounds: %+v", p.Stages)
	}
	tk.Labels = []string{"db"}
	want("when matches", "running todo todo todo")
	if got := s.State().Tickets("hot"); len(got) != 1 || got[0] != "ABC-1" {
		t.Errorf("tickets %v", got)
	}
	if (Progress{}).At().State != "" || (Progress{}).LastDir(-1) != "" {
		t.Error("an empty progress")
	}
}

func TestReports(t *testing.T) {
	setup(t, map[string]string{"hot.json": hotTub})
	s, f := open(t), All()[0]
	now := time.Now()
	r, _ := s.Start(Run{Ticket: "ABC-1", Flow: "hot", Step: "analyse", Session: "s1"})
	st := s.State()
	st.Report = []Reported{
		{Flow: "hot", Ticket: "ABC-1", Step: "analyse", State: Waiting, Ask: "gate 1", URL: "u", Since: now.Add(time.Minute)},
		{Flow: "hot", Ticket: "ABC-2", Step: "deploy", State: Done, Since: now.Add(-time.Hour)},
		{Flow: "other", Ticket: "ABC-3", Step: "x", State: Done, Since: now},
	}
	p := st.Progress(f, Ticket{Key: "ABC-1", Known: true})
	if g := p.At(); g.State != Waiting || g.Run.ID != r.ID || g.Run.Session != "s1" || g.URL != "u" {
		t.Errorf("a newer report wins, keeping the session: %+v", g)
	}
	st.Report[0].Who = "Michal"
	if p = st.Progress(f, Ticket{Key: "ABC-1", Known: true}); p.NeedsYou() || p.At().State != Elsewhere || p.At().Run.Text != "waits for Michal: gate 1" {
		t.Errorf("someone else's question isn't yours: %+v", p.At())
	}
	st.Report[0].Since = now.Add(-time.Minute)
	if g := st.Progress(f, Ticket{Key: "ABC-1", Known: true}).At(); g.State != Running {
		t.Errorf("an older one doesn't: %+v", g)
	}
	p = st.Progress(f, Ticket{Key: "ABC-2", Known: true})
	if g := p.Stages[len(p.Stages)-1]; g.Step.Name != "deploy" || g.State != Done || g.Run.Finished.IsZero() {
		t.Errorf("a step the file doesn't name is added: %+v", g)
	}
	if got := strings.Join(st.Tickets("hot"), " "); got != "ABC-1 ABC-2" {
		t.Errorf("newest first: %s", got)
	}
}

func TestStore(t *testing.T) {
	setup(t, nil)
	s := open(t)
	r := Run{Ticket: "ABC-1", Flow: "hot", Step: "a", Round: 1, Session: "s1", By: ByClaudia}
	first, err := s.Start(r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(r); !errors.Is(err, ErrTaken) {
		t.Errorf("the same round twice: %v", err)
	}
	if err := s.Move(first.ID, Waiting, Running, ""); err != nil {
		t.Fatal(err)
	}
	_ = s.Set(first.ID, Done, "ok")
	_ = s.Move(first.ID, Running, Waiting, "stopped")
	if got, _ := s.ByID(first.ID); got.State != Done || got.Text != "ok" || got.Finished.IsZero() || got.By != ByClaudia {
		t.Errorf("a report isn't overwritten: %+v", got)
	}
	if s.Set(99, Done, "") == nil {
		t.Error("set a run that doesn't exist")
	}
	if _, ok := s.ByID(99); ok {
		t.Error("found it, too")
	}
	if got, ok := s.BySession("s1"); !ok || got.ID != first.ID {
		t.Errorf("by session: %+v", got)
	}
	if _, ok := s.BySession(""); ok {
		t.Error("no session has no run")
	}
	_ = s.SetPaused(true)
	_ = s.SetPaused(true)
	if !s.State().Paused() {
		t.Error("paused")
	}
	_ = s.SetPaused(false)
	if s.State().Paused() {
		t.Error("resumed")
	}
	s.Close()
	if _, err := s.Start(Run{}); err == nil {
		t.Error("started on a closed database")
	}
	if len(s.Runs()) != 0 || len(s.State().Flags) != 0 || s.Set(1, Done, "") == nil || s.SetPaused(true) == nil {
		t.Error("a closed database has nothing")
	}
}

func TestNote(t *testing.T) {
	setup(t, map[string]string{"hot.json": hotTub})
	f := All()[0]
	note := func(i int) string { return Note(f, i, "ABC-1", "Maya Lin", "/bin/claudia") }
	has := func(s string, wants ...string) {
		t.Helper()
		for _, w := range wants {
			if !strings.Contains(s, w) {
				t.Errorf("missing %q in %s", w, s)
			}
		}
	}
	never, ask, auto := note(0), note(1), note(3)
	has(never, `"analyse" (1 of 4)`, "/bin/claudia ctl step done", "Post nothing")
	has(ask, "only what they approve", "Written by Claude, reviewed by Maya Lin", `"type":"panel"`)
	has(auto, "without asking", "Written by Claude, not reviewed by a person")
	if strings.Contains(never, "Written by Claude") || strings.Contains(auto, "Maya Lin") {
		t.Error("marked what isn't posted, or as reviewed what isn't")
	}
	f.Mark = Mark{Off: true}
	if strings.Contains(note(1), "Mark what you post") {
		t.Error("mark is off")
	}
	_ = f.Mark.UnmarshalJSON([]byte(`{"reviewed": "AI + {name}", "unreviewed": "AI \"alone\""}`))
	f.Mark.Off = false
	has(note(1), "AI + Maya Lin")
	has(note(3), `AI \"alone\"`)
	_ = f.Mark.UnmarshalJSON([]byte(`true`))
	if f.Mark.Off {
		t.Error("true leaves it on")
	}
	if got := (Mark{}).sentence(Ask, ""); got != "Written by Claude, reviewed by a person" {
		t.Errorf("no name: %q", got)
	}
}

func TestPrepare(t *testing.T) {
	setup(t, map[string]string{"hot.json": hotTub})
	s, f := open(t), All()[0]
	f.Launcher, f.Steps[0].PermissionMode = []string{"/f/start.sh"}, "plan"
	st := Start{Flow: f, Ticket: "ABC-1", Name: "analyse: x", Dir: "/code/x", Brief: "/b.md", By: ByYou, Round: 1}
	sp, err := s.Prepare(st)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := s.BySession(sp.ID)
	if !ok || r.ID != sp.Run || r.Dir != "/code/x" || r.Step != "analyse" {
		t.Errorf("run %+v", r)
	}
	if got := sp.Args[len(sp.Args)-1]; got != "/analyse ABC-1 /b.md" {
		t.Errorf("prompt %q", got)
	}
	if sp.Launcher[0] != "/f/start.sh" || sp.Args[0] != "--permission-mode" || sp.Args[1] != "plan" || !strings.HasPrefix(sp.Env[0], launch.RunEnv+"=") {
		t.Errorf("spec %+v", sp)
	}
	if _, err := s.Prepare(st); !errors.Is(err, ErrTaken) {
		t.Errorf("the round is taken: %v", err)
	}
	ps := []claude.Profile{{Name: "work"}, {Name: "bot"}}
	if p, err := (Flow{Profile: "bot"}).ProfileIn("/x", ps); err != nil || p.Name != "bot" {
		t.Errorf("%v %v", p, err)
	}
	if _, err := (Flow{Profile: "zz"}).ProfileIn("/x", ps); err == nil {
		t.Error("a profile that isn't there is an error, not another account")
	}
	if p, err := (Flow{}).ProfileIn("/x", ps); err != nil || p.Name == "" {
		t.Errorf("%v %v", p, err)
	}
}
