package watch

import (
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/MartyJRE/claudia/internal/atlassian"
	"github.com/MartyJRE/claudia/internal/claude"
	"github.com/MartyJRE/claudia/internal/config"
	"github.com/MartyJRE/claudia/internal/flow"
	"github.com/MartyJRE/claudia/internal/gitlab"
	"github.com/MartyJRE/claudia/internal/launch"
	"github.com/MartyJRE/claudia/internal/links"
	"github.com/MartyJRE/claudia/internal/repos"
	"github.com/MartyJRE/claudia/internal/state"
)

// Seams for tests.
var (
	startSession = launch.Start
	findRepos    = repos.Find
	heldFor      = 2 * time.Minute // between asking Jira about a ticket it held back
)

// fetchJira is the snapshot with what the workflows need.
func (w *watcher) fetchJira() (atlassian.JiraSnapshot, error) {
	s, err := w.atl.FetchJira()
	flows := flow.All()
	if err != nil || len(flows) == 0 {
		return s, err
	}
	var st flow.State
	if w.flows.store != nil {
		st = w.flows.store.State()
	}
	st.Report = flow.LoadReports().All(flows)
	queues, keys := st.Wanted(flows)
	if err := w.atl.AddFlows(&s, queues, keys); err != nil {
		logErr("workflow tickets:", err)
	}
	for id, e := range s.QueueErrs {
		logErr("queue of "+id+":", errors.New(e))
	}
	return s, nil
}

// autoStart is one step about to start on its own.
type autoStart struct {
	f      flow.Flow
	key    string
	queued bool
	room   flow.Room
	st     flow.State
	me     flowMe
	mrs    []gitlab.MR
	prof   claude.Profile // when the flow names one
}

// startFlows starts at most one automatic step, off the loop. Without Jira
// nothing starts on its own, since the ticket couldn't be checked first.
func (w *watcher) startFlows(flows []flow.Flow, st flow.State) {
	fw := &w.flows
	if w.atl == nil || st.Paused() {
		return
	}
	if fw.starting == nil {
		fw.starting = make(chan struct{}, 1)
	}
	if len(fw.starting) > 0 {
		return
	}
	for _, f := range flows {
		if !slices.ContainsFunc(f.Steps, func(s flow.Step) bool { return s.Start == flow.Auto }) {
			continue
		}
		room := flow.Room{Usage: w.usage(f)}
		room.Running, room.UnderWay = st.Load(f, fw.ticket)
		keys := st.Tickets(f.ID)
		slices.Reverse(keys) // who's been at it longest goes first
		var queued []string
		for _, is := range fw.queues[f.ID] {
			queued = append(queued, is.Key)
			if !slices.Contains(keys, is.Key) {
				keys = append(keys, is.Key)
			}
		}
		for _, key := range keys {
			a := autoStart{f: f, key: key, queued: slices.Contains(queued, key), room: room, st: st, me: fw.me, mrs: fw.mrs}
			if !st.May(f, fw.ticket(key), a.queued, room).OK || fw.holding(a) {
				continue
			}
			atl, store, profiles := w.atl, fw.store, w.store.Profiles
			fw.starting <- struct{}{}
			go func() {
				defer func() { <-fw.starting }()
				if why, err := a.start(atl, store, profiles); err != nil {
					logErr(f.Label+" "+key+":", err)
					fw.held.Store(a.id(), time.Now())
				} else if why != "" {
					fw.held.Store(a.id(), time.Now())
				}
			}()
			return
		}
	}
}

func (a autoStart) id() string { return a.f.ID + ":" + a.key }

func (fw *flowWatch) holding(a autoStart) bool {
	at, ok := fw.held.Load(a.id())
	return ok && time.Since(at.(time.Time)) < heldFor
}

// usage is the fullest plan window of the profile the flow runs on.
func (w *watcher) usage(f flow.Flow) float64 {
	dir := f.Dir
	if dir == "" {
		dir = repos.Root() + "/" + config.Get().WorkDir + "/x" // tickets are work
	}
	p, err := f.ProfileIn(dir, w.store.Profiles)
	if err != nil {
		return -1
	}
	l, ok := claude.ReadLimits(p.LimitsFile())
	if !ok {
		return -1
	}
	used, known := l.Used(time.Now())
	if !known {
		return -1
	}
	return used
}

// start reads the ticket again, and starts its step unless Jira says otherwise
// by now: why tells what held it back.
func (a autoStart) start(atl *atlassian.Client, s *flow.Store, profiles []claude.Profile) (why string, err error) {
	got, err := atl.Issues([]string{a.key})
	if err != nil {
		return "", err
	}
	if len(got) == 0 {
		return "Jira doesn't have it", nil
	}
	is := got[0]
	if is.AssigneeID != "" && is.AssigneeID != a.me.id {
		return "it's assigned to " + is.Assignee, nil
	}
	t := ticketOf(a.key, is, true)
	d := a.st.May(a.f, t, a.queued, a.room)
	if !d.OK {
		return d.Why, nil
	}
	step := a.f.Steps[d.Step]
	p := a.st.Progress(a.f, t)
	dir := a.f.Dir
	if dir == "" {
		if dir = p.LastDir(d.Step); dir == "" || !isDir(dir) {
			dir = a.clone()
		}
	}
	// fail leaves the step to you: it shows up in the Inbox.
	fail := func(text string) error {
		r, err := s.Start(flow.Run{Ticket: a.key, Flow: a.f.ID, Step: step.Name, Round: d.Round, By: flow.ByClaudia})
		if errors.Is(err, flow.ErrTaken) {
			return nil
		}
		if err != nil {
			return err
		}
		return s.Set(r.ID, flow.Failed, text)
	}
	if dir == "" {
		return "", fail("claudia can't tell which repo it belongs in, start it yourself to pick one")
	}
	prof, err := a.f.ProfileIn(dir, profiles)
	if err != nil {
		return "", fail(err.Error())
	}
	brief, err := atl.ExportBrief(a.key, state.Path("jira-export"))
	if err != nil {
		brief = "Jira (use the Atlassian MCP)"
	}
	sp, err := s.Prepare(flow.Start{Flow: a.f, Step: d.Step, Round: d.Round, Ticket: a.key, Name: title(step.Name, is.Summary, a.key),
		Dir: dir, Profile: prof, Brief: brief, MyName: a.me.name, By: flow.ByClaudia})
	if errors.Is(err, flow.ErrTaken) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	_ = links.Load().SetTicket(sp.ID, a.key)
	if _, err := startSession(sp); err != nil {
		return "", errors.Join(err, s.Set(sp.Run, flow.Failed, "couldn't start: "+err.Error()))
	}
	return "", nil
}

// clone is the one local repo the ticket's branch or MRs are in, or "".
func (a autoStart) clone() string {
	var projects []string
	for _, mr := range a.mrs {
		if claude.TicketFrom(mr.SourceBranch) == a.key && !slices.Contains(projects, mr.Project()) {
			projects = append(projects, mr.Project())
		}
	}
	var on, with []string
	for _, r := range findRepos(repos.Root()) {
		if claude.TicketFrom(r.Branch) == a.key {
			on = append(on, r.Dir)
		}
		if len(projects) == 1 && r.Project == projects[0] {
			with = append(with, r.Dir)
		}
	}
	for _, dirs := range [][]string{on, with} {
		if len(dirs) == 1 {
			return dirs[0]
		}
	}
	return ""
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func title(step, summary, key string) string {
	if summary == "" {
		summary = key
	}
	if r := []rune(summary); len(r) > 50 {
		summary = strings.TrimSpace(string(r[:49])) + "…"
	}
	return step + ": " + summary
}
