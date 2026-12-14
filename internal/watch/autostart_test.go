package watch

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MartyJRE/claudia/internal/atlassian"
	"github.com/MartyJRE/claudia/internal/claude"
	"github.com/MartyJRE/claudia/internal/flow"
	"github.com/MartyJRE/claudia/internal/gitlab"
	"github.com/MartyJRE/claudia/internal/launch"
	"github.com/MartyJRE/claudia/internal/links"
	"github.com/MartyJRE/claudia/internal/repos"
)

const selfServe = `{"label": "Self", "queue": "labels = hot-tub", "max_usage": 100, "steps": [
	{"name": "analyse", "start": "auto", "prompt": "/analyse {key}"},
	{"name": "implement", "start": "auto", "prompt": "/implement {key}"}]}`

type autoBench struct {
	w       *watcher
	s       *flow.Store
	mu      sync.Mutex
	started []launch.Spec
	fail    error
	// assignee of the ticket as Jira has it now.
	assignee string
	status   string
}

func (b *autoBench) specs() []launch.Spec {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]launch.Spec{}, b.started...)
}

func (b *autoBench) set(f func()) { b.mu.Lock(); f(); b.mu.Unlock() }

// turn is one look of the watcher, with the start it may have begun finished.
func (b *autoBench) turn() {
	b.w.watchFlows()
	for i := 0; i < 500 && len(b.w.flows.starting) > 0; i++ {
		time.Sleep(5 * time.Millisecond)
	}
}

func autoSetup(t *testing.T, file string) *autoBench {
	t.Helper()
	b := &autoBench{s: plug(t, map[string]string{"self.json": file}), status: "new"}
	catchNotes(t)
	issue := func() string {
		a := "null"
		if b.assignee != "" {
			a = fmt.Sprintf(`{"accountId": %q, "displayName": "Someone"}`, b.assignee)
		}
		return fmt.Sprintf(`{"key": "ABC-1", "fields": {"summary": "Export", "labels": ["hot-tub"], "assignee": %s, "status": {"name": "x", "statusCategory": {"key": %q}}}}`, a, b.status)
	}
	serveJira(t, func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		defer b.mu.Unlock()
		switch {
		case r.URL.Path == "/rest/api/3/myself":
			io.WriteString(w, `{"accountId": "me", "displayName": "Maya Lin"}`)
		case r.URL.Path == "/rest/api/3/search/jql" && strings.Contains(r.URL.Query().Get("jql"), "hot-tub"), strings.HasSuffix(r.URL.Path, "/bulkfetch"):
			io.WriteString(w, `{"issues": [`+issue()+`]}`)
		case r.URL.Path == "/rest/api/3/search/jql":
			io.WriteString(w, `{"issues": []}`)
		default:
			http.NotFound(w, r)
		}
	})
	b.w = newWatcher(claude.Profile{Name: "work", Dir: "/p/.claude-work"})
	t.Cleanup(b.w.flows.close)
	b.w.atl, _ = atlassian.New()
	oldStart, oldFind, oldHeld := startSession, findRepos, heldFor
	startSession = func(sp launch.Spec) (string, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.fail != nil {
			return "", b.fail
		}
		b.started = append(b.started, sp)
		return "x:1", nil
	}
	findRepos = func(string) []repos.Repo {
		return []repos.Repo{{Dir: "/code/pay", Branch: "devel", Project: "acme/pay"}, {Dir: "/code/mine", Branch: "feat/ABC-1/export"}}
	}
	t.Cleanup(func() { startSession, findRepos, heldFor = oldStart, oldFind, oldHeld })
	s, err := b.w.fetchJira()
	if err != nil {
		t.Fatal(err)
	}
	b.w.jira(s)
	return b
}

func TestAutoStart(t *testing.T) {
	b := autoSetup(t, selfServe)
	b.turn()
	b.turn()
	got := b.specs()
	if len(got) != 1 || got[0].Dir != "/code/mine" || got[0].Name != "analyse: Export" || !strings.Contains(strings.Join(got[0].Args, " "), "reviewed by Maya Lin") {
		t.Fatalf("one start, in the repo on its branch: %+v", got)
	}
	if k, _ := links.Load().Ticket(got[0].ID); k != "ABC-1" {
		t.Errorf("linked to %q", k)
	}
	r, _ := b.s.ByID(got[0].Run)
	if r.By != flow.ByClaudia || r.Round != 1 {
		t.Errorf("%+v", r)
	}
	for _, st := range []string{flow.Waiting, flow.Failed} {
		_ = b.s.Set(r.ID, st, "x")
		b.turn()
	}
	if n := len(b.specs()); n != 1 {
		t.Errorf("a question or a failure stops the ticket, started %d", n)
	}
	_ = b.s.SetPaused(true)
	_ = b.s.Set(r.ID, flow.Done, "x")
	b.turn()
	if n := len(b.specs()); n != 1 {
		t.Error("started while paused")
	}
	_ = b.s.SetPaused(false)
	b.turn()
	b.turn()
	if got = b.specs(); len(got) != 2 || !strings.HasPrefix(got[1].Name, "implement") {
		t.Errorf("then the next step, once: %+v", got)
	}
}

func TestAutoStartChecksJira(t *testing.T) {
	b := autoSetup(t, selfServe)
	b.set(func() { b.assignee = "someone-else" })
	b.turn()
	if len(b.specs()) != 0 {
		t.Fatal("took a ticket someone else has by now")
	}
	b.set(func() { b.assignee = "" })
	b.turn()
	if len(b.specs()) != 0 {
		t.Error("asks Jira again at once")
	}
	heldFor = 0
	b.set(func() { b.status = "done" })
	b.turn()
	if len(b.specs()) != 0 {
		t.Error("started on a closed ticket")
	}
	b.set(func() { b.status, b.assignee = "new", "me" })
	b.turn()
	if len(b.specs()) != 1 {
		t.Error("mine is fine")
	}
}

func TestAutoStartNeedsYou(t *testing.T) {
	b := autoSetup(t, selfServe)
	findRepos = func(string) []repos.Repo { return nil }
	b.turn()
	b.turn()
	if rs := b.s.Runs(); len(rs) != 1 || rs[0].State != flow.Failed || !strings.Contains(rs[0].Text, "which repo") || len(b.specs()) != 0 {
		t.Errorf("no repo to run in: %+v", rs)
	}

	b = autoSetup(t, selfServe)
	b.fail = errors.New("no tmux")
	b.turn()
	if rs := b.s.Runs(); len(rs) != 1 || rs[0].State != flow.Failed || !strings.Contains(rs[0].Text, "no tmux") {
		t.Errorf("tmux failed: %+v", rs)
	}

	b = autoSetup(t, strings.Replace(selfServe, `"label"`, `"profile": "nobody", "label"`, 1))
	b.turn()
	if rs := b.s.Runs(); len(rs) != 1 || !strings.Contains(rs[0].Text, "no Claude profile") {
		t.Errorf("no such profile: %+v", rs)
	}
}

func TestAutoStartUsage(t *testing.T) {
	b := autoSetup(t, strings.Replace(selfServe, `"max_usage": 100`, `"max_usage": 60`, 1))
	b.turn()
	if len(b.specs()) != 0 {
		t.Error("started without knowing the plan usage")
	}
	p := b.w.store.Profiles[0]
	limits := func(five, week float64) {
		t.Helper()
		later := time.Now().Add(time.Hour).Unix()
		body := fmt.Sprintf(`{"rate_limits": {"five_hour": {"used_percentage": %f, "resets_at": %d}, "seven_day": {"used_percentage": %f, "resets_at": %d}}, "at": 1}`, five, later, week, later)
		if err := os.WriteFile(p.LimitsFile(), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	limits(10, 61)
	b.turn()
	if len(b.specs()) != 0 {
		t.Error("started over the limit")
	}
	limits(10, 59)
	b.turn()
	if len(b.specs()) != 1 {
		t.Error("under the limit it starts")
	}
}

func TestAutoClone(t *testing.T) {
	old := findRepos
	t.Cleanup(func() { findRepos = old })
	rs := []repos.Repo{{Dir: "/a", Project: "acme/pay"}, {Dir: "/b", Branch: "x"}}
	findRepos = func(string) []repos.Repo { return rs }
	m := mr(1, "x")
	m.SourceBranch = "feat/ABC-1/x"
	m.References.Full = "acme/pay!1"
	a := autoStart{key: "ABC-1", mrs: []gitlab.MR{m}}
	if got := a.clone(); got != "/a" {
		t.Errorf("the clone of its MR: %q", got)
	}
	rs = append(rs, repos.Repo{Dir: "/a2", Project: "acme/pay"})
	if got := a.clone(); got != "" {
		t.Errorf("two clones, no telling: %q", got)
	}
	rs = append(rs, repos.Repo{Dir: "/c", Branch: "feat/ABC-1/x"})
	if got := a.clone(); got != "/c" {
		t.Errorf("the one on its branch: %q", got)
	}
	if got := title("a", strings.Repeat("é", 60), ""); got != "a: "+strings.Repeat("é", 49)+"…" {
		t.Error(got)
	}
	if got := title("a", "", "ABC-1"); got != "a: ABC-1" {
		t.Error(got)
	}
	if isDir(filepath.Join(t.TempDir(), "x")) {
		t.Error("isDir")
	}
}
