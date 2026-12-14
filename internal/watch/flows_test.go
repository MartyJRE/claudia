package watch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MartyJRE/claudia/internal/atlassian"
	"github.com/MartyJRE/claudia/internal/claude"
	"github.com/MartyJRE/claudia/internal/flow"
)

const hotTub = `{"label": "Hot tub", "steps": [
	{"name": "analyse", "prompt": "/analyse {key}"},
	{"name": "implement", "start": "ask", "prompt": "/implement {key}"},
	{"name": "test plan", "start": "auto", "prompt": "plan {key}"}]}`

// plug drops workflow files in and opens the run log beside the watcher's.
func plug(t *testing.T, files map[string]string) *flow.Store {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	_ = os.MkdirAll(flow.Dir(), 0o755)
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(flow.Dir(), name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = flow.Reload()
	s, err := flow.Open()
	if err != nil {
		t.Fatal(err)
	}
	old := processSessions
	processSessions = func() map[string]claude.Proc { return nil }
	t.Cleanup(func() {
		processSessions = old
		s.Close()
		_ = os.RemoveAll(flow.Dir())
		_, _ = flow.Reload()
	})
	return s
}

func bodies(s *sent) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, n := range s.notes {
		out = append(out, n.title+" | "+n.subtitle+" | "+n.body)
	}
	return strings.Join(out, "\n")
}

func TestWatchFlows(t *testing.T) {
	s := plug(t, map[string]string{"hot.json": hotTub})
	got := catchNotes(t)
	w := newWatcher()
	t.Cleanup(w.flows.close)
	w.jira(atlassian.JiraSnapshot{Sprint: []atlassian.Issue{{Key: "ABC-1", Summary: "Export"}, {Key: "ABC-2", Category: "done"}}})
	old, _ := s.Start(flow.Run{Ticket: "ABC-3", Flow: "hot", Step: "analyse", Session: "s3"})
	_ = s.Set(old.ID, flow.Waiting, "an old question")
	w.watchFlows()
	if b := bodies(got); b != "" {
		t.Errorf("what was there before isn't news: %s", b)
	}
	r, _ := s.Start(flow.Run{Ticket: "ABC-1", Flow: "hot", Step: "analyse", Session: "s1"})
	_ = s.Set(r.ID, flow.Waiting, "A or B?")
	closed, _ := s.Start(flow.Run{Ticket: "ABC-2", Flow: "hot", Step: "analyse"})
	_ = s.Set(closed.ID, flow.Waiting, "moot")
	w.watchFlows()
	w.watchFlows()
	if b := bodies(got); b != "Hot tub needs you | ABC-1 Export | analyse asks: A or B?" {
		t.Errorf("once, and not for a closed ticket: %q", b)
	}
	// You answered in its window: it works again.
	w.flows.sessions = []claude.Session{{ID: "s1", Live: &claude.Live{SessionID: "s1", Status: claude.StatusBusy, UpdatedAt: time.Now().Add(time.Minute).UnixMilli()}}}
	w.watchFlows()
	if run, _ := s.ByID(r.ID); run.State != flow.Running {
		t.Errorf("run %+v", run)
	}
	_ = s.Set(r.ID, flow.Done, "plan ready")
	w.watchFlows()
	if b := bodies(got); !strings.HasSuffix(b, "start implement? analyse: plan ready") {
		t.Errorf("an approval: %q", b)
	}
}

func TestWatchFlowStatus(t *testing.T) {
	plug(t, map[string]string{"fac.json": `{"label": "Factory", "status": ["fac-status"]}`,
		"fac-status": "#!/bin/sh\n" + `echo '[{"ticket": "ABC-1", "step": "gate", "state": "waiting", "ask": "approve?", "url": "https://x"}]'` + "\n"})
	got := catchNotes(t)
	w := newWatcher()
	t.Cleanup(w.flows.close)
	w.watchFlows()
	for i := 0; i < 300 && len(flow.LoadReports().Runs) == 0; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	w.watchFlows()
	if b := bodies(got); b != "Factory needs you | ABC-1  | gate asks: approve?" {
		t.Errorf("%q", b)
	}
	if got.notes[0].url != "https://x" {
		t.Errorf("%+v", got.notes[0])
	}
}
