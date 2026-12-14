package ui

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/MartyJRE/claudia/internal/atlassian"
	"github.com/MartyJRE/claudia/internal/claude"
	"github.com/MartyJRE/claudia/internal/config"
	"github.com/MartyJRE/claudia/internal/flow"
	"github.com/MartyJRE/claudia/internal/launch"
)

// flowsModelShell has a ticket in each state: ABC-1 runs, ABC-2 asks, ABC-4
// waits for an OK, ABC-5 failed, ABC-6 is done, ABC-7 queued.
func flowsModelShell(t *testing.T) *Model {
	t.Helper()
	m := newModelShell(t)
	m.width, m.height = 200, 50
	plugShell(t, m, map[string]string{"hot.json": strings.Replace(hotTubShell, `"label"`, `"queue": "q", "label"`, 1)})
	m.atl = &atlassian.Client{Base: "https://x.atlassian.net"}
	for _, k := range []string{"ABC-4", "ABC-5", "ABC-6"} {
		m.jira.Team = append(m.jira.Team, atlassian.Issue{Key: k, Summary: "Summary of " + k, Labels: []string{"db"}})
	}
	m.jira.Queues = map[string][]atlassian.Issue{"hot": {{Key: "ABC-7", Summary: "Waiting its turn"}, {Key: "ABC-1", Summary: "taken already"}}}
	s, _ := m.flowDB()
	run := func(key, step, state, text, session string) {
		t.Helper()
		time.Sleep(2 * time.Millisecond)
		r, err := s.Start(flow.Run{Ticket: key, Flow: "hot", Step: step, Session: session, Dir: "/code"})
		if err != nil {
			t.Fatal(err)
		}
		if state != flow.Running {
			_ = s.Set(r.ID, state, text)
		}
	}
	for _, st := range []string{"analyse", "implement", "db check", "test plan"} {
		run("ABC-6", st, flow.Done, "did "+st, "")
	}
	run("ABC-5", "analyse", flow.Done, "plan", "")
	run("ABC-5", "implement", flow.Failed, "the tests don't pass", "")
	run("ABC-4", "analyse", flow.Done, "plan ready", "cccccccc-idle")
	run("ABC-2", "analyse", flow.Waiting, "A or B?", "")
	run("ABC-1", "analyse", flow.Running, "", m.sessions[1].ID)
	now := time.Now()
	m.sessions[1].Recent = []claude.Call{{At: now.Add(-time.Minute), Activity: claude.Activity{Verb: "reading", Detail: "main.go"}},
		{At: now, Activity: claude.Activity{Verb: "editing", Detail: "app.go"}}}
	m.sessions[1].Spent = []claude.Minute{{At: now.Unix()/60 - 1, Output: 500}, {At: now.Unix() / 60, Output: 1000}, {At: 1, Output: 9}}
	m.reindex()
	m.checkFlows()
	m.switchView(vFlows)
	return m
}

func selectFlowShell(t *testing.T, m *Model, key string) {
	t.Helper()
	for i, r := range m.vis.flows {
		if r.key == key {
			m.cur[vFlows].pos = i
			return
		}
	}
	t.Fatalf("%s isn't listed: %+v", key, m.vis.flows)
}

func TestFlowsTabShownShell(t *testing.T) {
	m := newModelShell(t)
	lacksShell(t, "without a workflow", screenShell(m), "Flows")
	withConfig(t, func(c *config.Config) { c.Tabs = []string{"Flows", "Jira"} })
	if got := tabs(); len(got) != 1 || got[0] != vJira {
		t.Errorf("listed but nothing to show: %v", got)
	}
	withConfig(t, func(c *config.Config) { c.Tabs = nil })
	m = flowsModelShell(t)
	if ts := tabs(); ts[len(ts)-1] != vFlows {
		t.Errorf("last, so the others keep their digits: %v", ts)
	}
	m.width = 90
	if bar := strings.Split(screenShell(m), "\n")[2]; !strings.Contains(bar, "Flows") || !strings.HasPrefix(bar, "‹") {
		t.Errorf("the open tab stays in sight: %q", bar)
	}
	_ = os.RemoveAll(flow.Dir())
	m.checkFlows()
	m.Update(flashMsg{})
	if m.view == vFlows {
		t.Error("unplugging the last workflow leaves the tab")
	}
}

func TestFlowsPipelinesShell(t *testing.T) {
	m := flowsModelShell(t)
	var keys []string
	for _, r := range m.vis.flows {
		keys = append(keys, r.key)
	}
	if got := strings.Join(keys, " "); got != "ABC-1 ABC-2 ABC-4 ABC-5 ABC-6 ABC-7" {
		t.Errorf("newest first, then the queue without who's in already: %s", got)
	}
	selectFlowShell(t, m, "ABC-1")
	s := screenShell(m)
	containsAllShell(t, "pipelines", s, "Flows 3", "1 running · 3 waiting on you · 1 queued", "you start it", "asks you first",
		"analyse asks", "approve implement", "implement failed", " done ", "in the queue", "Waiting its turn",
		"ABC-1 · analyse", "reading", "editing     app.go", "limits", "automatic up to 1", "shown once its profile")
	for key, want := range map[string][]string{
		"ABC-2": {"A or B?", "draft an answer"},
		"ABC-4": {"plan ready", "approve and start implement"},
		"ABC-5": {"the tests don't pass", "try implement again"},
		"ABC-6": {"ABC-6 · done", "did test plan", "run a step again"},
		"ABC-7": {"ABC-7 · in the queue", "start analyse"},
	} {
		selectFlowShell(t, m, key)
		containsAllShell(t, key, screenShell(m), want...)
	}
	s1, _ := m.flowDB()
	time.Sleep(2 * time.Millisecond)
	fixed, _ := s1.Start(flow.Run{Ticket: "ABC-5", Flow: "hot", Step: "implement"})
	_ = s1.Set(fixed.ID, flow.Done, "ok")
	m.checkFlows()
	selectFlowShell(t, m, "ABC-5")
	containsAllShell(t, "held back", screenShell(m), "next: db check", "db check is held back: 1 running, the limit is 1")
	m.height = 24
	selectFlowShell(t, m, "ABC-2")
	containsAllShell(t, "short", screenShell(m), "ABC-2  analyse asks: A or B?", "draft an answer")
	selectFlowShell(t, m, "ABC-1")
	containsAllShell(t, "short, running", screenShell(m), "analyse: ")

	m.filter.SetValue("abc-5")
	m.refilter()
	if len(m.vis.flows) != 1 {
		t.Errorf("filtered %d", len(m.vis.flows))
	}
	m.filter.SetValue("")
	m.jira.Team[0].Category = "done"
	m.reindex()
	if len(m.vis.flows) != 5 {
		t.Error("a closed ticket is hidden")
	}
	pressShell(m, "d")
	if len(m.vis.flows) != 6 {
		t.Error("d shows it")
	}
}

// Every size and number of steps fills the screen exactly.
func TestFlowsFitShell(t *testing.T) {
	m := flowsModelShell(t)
	still := false
	eight := []string{}
	for i := range 8 {
		eight = append(eight, fmt.Sprintf(`{"name": "step number %d", "prompt": "x"}`, i))
	}
	for _, steps := range []string{`{"name": "go", "prompt": "x"}`, strings.Join(eight, ",")} {
		body := `{"label": "Other", "status": ["x"], "steps": [` + steps + `]}`
		_ = os.WriteFile(flow.Dir()+"/other.json", []byte(body), 0o600)
		m.checkFlows()
		m.flows.Report = []flow.Reported{{Flow: "other", Ticket: "ABC-3", Step: "surprise", State: flow.Waiting, Ask: "ok?"}}
		m.flows.Report = append(m.flows.Report, flow.Reported{Flow: "other", Ticket: "ABC-3", Step: "gate", State: flow.Waiting, Who: "Michal", Ask: "merge?"})
		m.flowErrs = map[string]string{"hot": "a queue with a mistake"}
		for _, anim := range []*bool{nil, &still} {
			withConfig(t, func(c *config.Config) { c.AnimationsRaw = anim })
			for _, size := range [][2]int{{224, 59}, {160, 45}, {120, 40}, {80, 24}, {40, 14}, {20, 9}} {
				m.width, m.height = size[0], size[1]
				m.refilter()
				for _, open := range []bool{false, true} {
					m.flowOpen = open
					for pos := range m.vis.flows {
						m.cur[vFlows].pos = pos
						lines := strings.Split(m.listFlows(m.height-8), "\n")
						if want := max(1, m.height-8); len(lines) != want {
							t.Fatalf("%v open %v: %d lines, want %d", size, open, len(lines), want)
						}
						for _, l := range lines {
							if w := ansi.StringWidth(l); w > m.width {
								t.Fatalf("%v open %v: a line %d wide", size, open, w)
							}
						}
						if key := m.vis.flows[pos].key; size[0] >= 80 && !strings.Contains(plainShell(strings.Join(lines, "\n")), key) {
							t.Errorf("%v open %v: the selected %s is out of sight", size, open, key)
						}
					}
				}
			}
		}
	}
}

func TestFlowsAnimateShell(t *testing.T) {
	m := flowsModelShell(t)
	if !m.animates() {
		t.Error("a running step moves")
	}
	a := m.listFlows(40)
	m.frame += 5
	if m.listFlows(40) == a {
		t.Error("the frame changes nothing")
	}
	still := false
	withConfig(t, func(c *config.Config) { c.AnimationsRaw = &still })
	a = m.listFlows(40)
	m.frame += 5
	if m.listFlows(40) != a || m.animates() {
		t.Error("animations off stands still")
	}
	withConfig(t, func(c *config.Config) { c.AnimationsRaw = nil })
	m.vis.flows = m.vis.flows[len(m.vis.flows)-1:]
	if m.animates() {
		t.Error("a queue alone doesn't move")
	}
}

func TestFlowsCockpitShell(t *testing.T) {
	m := flowsModelShell(t)
	selectFlowShell(t, m, "ABC-5")
	pressShell(m, " ")
	containsAllShell(t, "cockpit", screenShell(m), "tickets", "the tests don't pass", "starts on its own", "try implement again", "all tickets")
	pressShell(m, "j")
	if r, _ := m.currentFlow(); r.key != "ABC-6" || !m.flowOpen {
		t.Error("down goes to the next ticket")
	}
	if cmd := pressShell(m, "esc"); m.flowOpen || isQuitShell(cmd) {
		t.Error("esc goes back rather than quitting")
	}
}

func TestFlowsKeysShell(t *testing.T) {
	m := flowsModelShell(t)
	t.Setenv("TMUX", "x")
	var went []string
	fake(t, &switchClient, func(target string) error { went = append(went, target); return nil })
	pressShell(m, "p")
	if !m.flows.Paused() || !strings.Contains(screenShell(m), "automatic steps paused") {
		t.Error("p pauses")
	}
	pressShell(m, "p")
	if m.flows.Paused() {
		t.Error("and lets go")
	}
	selectFlowShell(t, m, "ABC-7")
	pressShell(m, "enter")
	if m.chooser == nil || m.chooser.title != "Hot tub for ABC-7" {
		t.Fatal("a queued ticket offers its steps")
	}
	pressShell(m, "esc")
	if pressShell(m, "o") == nil {
		t.Error("o opens Jira")
	}
	pressShell(m, "M")
	if !strings.Contains(m.flash, "no MR on ABC-7") {
		t.Errorf("flash %q", m.flash)
	}
	selectFlowShell(t, m, "ABC-1")
	if pressShell(m, "M") == nil {
		t.Error("M opens the MR")
	}
	m.sessions[1].pane = m.sessions[0].pane
	pressShell(m, "enter")
	pressShell(m, "c") // running: to the steps, the cursor on it
	pressShell(m, "enter")
	if len(went) != 2 {
		t.Errorf("both go to its session: %v", went)
	}
	var started []launch.Spec
	fake(t, &startSession, func(sp launch.Spec) (string, error) { started = append(started, sp); return "", errors.New("x") })
	selectFlowShell(t, m, "ABC-6")
	pressShell(m, "c")
	if m.chooser == nil {
		t.Error("a finished ticket can run a step again")
	}
	pressShell(m, "esc", "J")
	if m.view != vJira {
		t.Error("J goes to the ticket")
	}
	m.switchView(vFlows)
	m.vis.flows = nil
	if pressShell(m, "o") != nil {
		t.Error("nothing selected, nothing opened")
	}
}

func TestFlowTimesShell(t *testing.T) {
	for d, want := range map[time.Duration]string{61 * time.Second: "1:01", 90 * time.Minute: "1h30", 72 * time.Hour: "3d", -time.Second: "0:00"} {
		if got := runTime(d); got != want {
			t.Errorf("runTime(%s) = %s", d, got)
		}
	}
	for d, want := range map[time.Duration]string{5 * time.Second: "5s", 31 * time.Minute: "31m", 2 * time.Hour: "2h00"} {
		if got := spanText(d); got != want {
			t.Errorf("spanText(%s) = %s", d, got)
		}
	}
	if got := stageTime(flow.Stage{State: flow.Running}); got != "running" {
		t.Error(got)
	}
}
