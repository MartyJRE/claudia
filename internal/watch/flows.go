package watch

import (
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/MartyJRE/claudia/internal/atlassian"
	"github.com/MartyJRE/claudia/internal/claude"
	"github.com/MartyJRE/claudia/internal/flow"
	"github.com/MartyJRE/claudia/internal/gitlab"
	"github.com/MartyJRE/claudia/internal/state"
	"github.com/MartyJRE/claudia/internal/tmux"
)

// flowWatch is what the watcher keeps about workflows between polls.
type flowWatch struct {
	store    *flow.Store
	issues   map[string]atlassian.Issue
	queues   map[string][]atlassian.Issue
	mrs      []gitlab.MR
	me       flowMe
	sessions []claude.Session // as last listed
	told     map[string]bool  // nil until the first look
	polling  chan struct{}
	polled   time.Time
	starting chan struct{}
	held     sync.Map // ticket and step → when it was last held back by Jira
}

type flowMe struct{ id, name string }

func (fw *flowWatch) close() {
	if fw.store != nil {
		_ = fw.store.Close()
	}
}

func (fw *flowWatch) setIssues(s atlassian.JiraSnapshot) {
	fw.issues, fw.queues, fw.me = s.Known(), s.Queues, flowMe{s.MyID, s.MyName}
}

func (fw *flowWatch) ticket(key string) flow.Ticket {
	is, ok := fw.issues[key]
	return ticketOf(key, is, ok)
}

func ticketOf(key string, is atlassian.Issue, known bool) flow.Ticket {
	return flow.Ticket{Key: key, Type: is.Type, Status: is.Status, Labels: is.Labels, Known: known, Closed: is.Category == "done"}
}

func logErr(what string, err error) {
	fmt.Fprintln(os.Stderr, time.Now().Format(time.TimeOnly), what, err)
}

// watchFlows follows the workflows' runs and tells you when one needs you.
func (w *watcher) watchFlows() {
	fw := &w.flows
	if _, err := flow.Reload(); err != nil {
		logErr("workflow left out:", err)
	}
	flows := flow.All()
	if len(flows) == 0 {
		return
	}
	if fw.store == nil {
		s, err := flow.Open()
		if err != nil {
			logErr("workflows:", err)
			return
		}
		fw.store = s
	}
	if fw.issues == nil {
		var s atlassian.JiraSnapshot
		state.Load("cache-jira.json", &s)
		fw.setIssues(s)
	}
	fw.poll(flows)
	st := fw.store.State()
	if fw.settle(st, time.Now()) {
		st = fw.store.State()
	}
	st.Report = flow.LoadReports().All(flows)
	fw.tell(flows, st)
	w.startFlows(flows, st)
}

// poll runs the status commands once a minute, off the loop.
func (fw *flowWatch) poll(flows []flow.Flow) {
	if fw.polling == nil {
		fw.polling = make(chan struct{}, 1)
	}
	if time.Since(fw.polled) < time.Minute {
		return
	}
	select {
	case fw.polling <- struct{}{}:
	default:
		return
	}
	fw.polled = time.Now()
	go func() {
		defer func() { <-fw.polling }()
		if err := flow.Poll(flows); err != nil {
			logErr("workflow status:", err)
		}
	}()
}

// settle updates runs whose session stopped without a word, or went on after
// your answer.
func (fw *flowWatch) settle(st flow.State, now time.Time) bool {
	var procs map[string]claude.Proc
	changed := false
	for _, r := range st.Runs {
		if !r.Open() || r.Session == "" {
			continue
		}
		if procs == nil {
			procs = processSessions()
		}
		_, starting := procs[r.Session]
		if to, text, ok := flow.Settle(r, fw.live(r.Session), starting, now); ok {
			if err := fw.store.Move(r.ID, r.State, to, text); err != nil {
				logErr("workflows:", err)
				continue
			}
			changed = true
		}
	}
	return changed
}

func (fw *flowWatch) live(session string) *claude.Live {
	for _, s := range fw.sessions {
		if s.ID == session {
			return s.Live
		}
	}
	return nil
}

// tell notifies once of each approval, question and failure; what's there when
// the watcher starts isn't news.
func (fw *flowWatch) tell(flows []flow.Flow, st flow.State) {
	first := fw.told == nil
	told := map[string]bool{}
	for _, f := range flows {
		for _, key := range st.Tickets(f.ID) {
			p := st.Progress(f, fw.ticket(key))
			text, _, ok := p.Pending()
			if !ok || fw.issues[key].Category == "done" {
				continue
			}
			id := p.PendingID()
			told[id] = true
			if first || fw.told[id] {
				continue
			}
			g := p.At()
			n := note{title: f.Label + " needs you", subtitle: key + " " + fw.issues[key].Summary, body: oneLine(text), thread: "flow", id: "flow:" + f.ID + ":" + key, url: g.URL}
			if l := fw.live(g.Run.Session); l != nil {
				if pane, ok := tmux.NewLocator().Pane(l.PID); ok {
					n.target = pane.Target() + "." + pane.Index
					if looking(n.target) {
						continue
					}
				}
			}
			notify(n)
		}
	}
	fw.told = told
}
