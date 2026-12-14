package flow

import (
	"strings"
	"testing"
	"time"

	"github.com/MartyJRE/claudia/internal/claude"
)

func TestPoll(t *testing.T) {
	setup(t, map[string]string{
		"fac.json": `{"label": "Factory", "status": ["fac-status", "all"]}`,
		"hot.json": hotTub,
		"fac-status": "#!/bin/sh\n" +
			`echo '[{"ticket": "ABC-1", "step": "plan", "state": "waiting", "ask": "'$1'", "url": "u"}, {"ticket": "ABC-2", "step": "plan", "state": "done", "since": "2026-12-01T10:00:00Z"}]'` + "\n",
	})
	if err := Poll(All()); err != nil {
		t.Fatal(err)
	}
	first := LoadReports().All(All())
	if len(first) != 2 || first[0].Flow != "fac" || first[0].Ask != "all" || first[0].Since.IsZero() || first[1].Since.Day() != 1 {
		t.Fatalf("%+v", first)
	}
	if err := Poll(All()); err != nil {
		t.Fatal(err)
	}
	if again := LoadReports().All(All()); !again[0].Since.Equal(first[0].Since) {
		t.Error("the same question keeps the time it came")
	}
	old := statusTimeout
	statusTimeout = 300 * time.Millisecond
	t.Cleanup(func() { statusTimeout = old })
	for script, want := range map[string]string{
		"echo first >&2; echo 'no such run' >&2; exit 3": "no such run",
		"exit 3":                       "exit status 3",
		"echo nope":                    "didn't print a JSON list",
		`echo '[{"ticket": "ABC-1"}]'`: "item 1 needs",
		"sleep 5":                      "took over",
	} {
		drop(t, "fac-status", "#!/bin/sh\n"+script+"\n")
		if err := Poll(All()); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", script, err)
		}
		r := LoadReports()
		if len(r.All(All())) != 2 || !strings.Contains(r.Errs["fac"], want) {
			t.Errorf("%s: the last answer stays, beside the error: %+v", script, r)
		}
	}
	if got := LoadReports().All(nil); len(got) != 0 {
		t.Errorf("an unplugged workflow still reports: %v", got)
	}
}

func TestSettle(t *testing.T) {
	now := time.Now()
	live := func(st claude.Status, ago time.Duration) *claude.Live {
		return &claude.Live{Status: st, UpdatedAt: now.Add(-ago).UnixMilli()}
	}
	run := func(st string, ago time.Duration) Run {
		return Run{State: st, Started: now.Add(-ago), Updated: now.Add(-ago)}
	}
	for what, c := range map[string]struct {
		r        Run
		l        *claude.Live
		starting bool
		to       string
	}{
		"just started":              {run(Running, time.Second), nil, false, ""},
		"never came up, or ended":   {run(Running, time.Hour), nil, false, Waiting},
		"held at startup":           {run(Running, time.Hour), nil, true, ""},
		"working":                   {run(Running, time.Hour), live(claude.StatusBusy, time.Minute), false, ""},
		"at a permission prompt":    {run(Running, time.Hour), live(claude.StatusWaiting, time.Hour), false, ""},
		"stopped a moment ago":      {run(Running, time.Hour), live(claude.StatusIdle, time.Second), false, ""},
		"stopped without a word":    {run(Running, time.Hour), live(claude.StatusIdle, 2*time.Minute), false, Waiting},
		"asked, finishing its turn": {run(Waiting, time.Second), live(claude.StatusBusy, 900*time.Millisecond), false, ""},
		"answered":                  {run(Waiting, time.Hour), live(claude.StatusBusy, time.Second), false, Running},
		"asked and idle":            {run(Waiting, time.Hour), live(claude.StatusIdle, time.Hour), false, ""},
		"done stays done":           {run(Done, time.Hour), nil, false, ""},
	} {
		if to, text, ok := Settle(c.r, c.l, c.starting, now); to != c.to || ok != (c.to != "") || ok && to == Waiting && text == "" {
			t.Errorf("%s: %q %q %v", what, to, text, ok)
		}
	}
}

func TestPending(t *testing.T) {
	setup(t, map[string]string{"hot.json": hotTub})
	s, f := open(t), All()[0]
	p := func() Progress { return s.State().Progress(f, Ticket{Key: "ABC-1", Known: true}) }
	if _, _, ok := p().Pending(); ok {
		t.Error("nothing started, nothing pending")
	}
	if _, ok := p().Before(); ok {
		t.Error("nothing before the first step")
	}
	r, _ := s.Start(Run{Ticket: "ABC-1", Flow: "hot", Step: "analyse"})
	_ = s.Set(r.ID, Waiting, "A or B?")
	one := p().PendingID()
	if text, _, _ := p().Pending(); text != "analyse asks: A or B?" {
		t.Error(text)
	}
	_ = s.Set(r.ID, Waiting, "B or C?")
	if p().PendingID() == one {
		t.Error("another question is another item")
	}
	_ = s.Set(r.ID, Failed, "no access")
	if text, _, _ := p().Pending(); text != "analyse failed: no access" {
		t.Error(text)
	}
	_ = s.Set(r.ID, Done, "plan ready")
	if text, since, _ := p().Pending(); text != "start implement? analyse: plan ready" || since.IsZero() {
		t.Error(text, since)
	}
	_ = s.Set(r.ID, Done, "")
	if text, _, _ := p().Pending(); text != "start implement?" {
		t.Error(text)
	}
	time.Sleep(2 * time.Millisecond)
	r, _ = s.Start(Run{Ticket: "ABC-1", Flow: "hot", Step: "implement"})
	_ = s.Set(r.ID, Done, "")
	time.Sleep(2 * time.Millisecond)
	r, _ = s.Start(Run{Ticket: "ABC-1", Flow: "hot", Step: "test plan"})
	_ = s.Set(r.ID, Done, "")
	if b, ok := p().Before(); !ok || b.Step.Name != "test plan" {
		t.Errorf("finished: %+v", b)
	}
}
