package flow

import (
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
	"time"
)

// Where a step of a ticket stands, besides the states of a run.
const (
	Todo    = "todo"
	Approve = "approve" // the step before is done, and this one asks first
	Skipped = "skipped"
	// Elsewhere is a question to someone other than you, from a status command.
	Elsewhere = "elsewhere"
)

// Reported is a run's state from a flow's status command.
type Reported struct {
	Flow   string    `json:"flow"`
	Ticket string    `json:"ticket"`
	Step   string    `json:"step"`
	State  string    `json:"state"`
	Ask    string    `json:"ask"`
	Who    string    `json:"who"` // who it waits for, when that's not you
	URL    string    `json:"url"`
	Since  time.Time `json:"since"`
}

// Stage is one step of a ticket's way through a flow.
type Stage struct {
	Step  Step
	State string
	Run   Run // the run it's in, if there is one
	Round int // how many times it ran, counting runs that no longer count
	URL   string
}

type Progress struct {
	Flow   Flow
	Ticket string
	Stages []Stage
}

// Progress works out each step's state from the runs. A step run again makes
// what came after it count as not done yet.
func (s State) Progress(f Flow, t Ticket) Progress {
	p := Progress{Flow: f, Ticket: t.Key}
	latest := map[string]Run{}
	for _, r := range s.Runs {
		if r.Flow == f.ID && r.Ticket == t.Key {
			latest[r.Step] = r
		}
	}
	var since time.Time
	ready := false // everything before is done
	for i, st := range f.Steps {
		g := Stage{Step: st, State: Todo}
		r, ran := latest[st.Name]
		g.Round = r.Round
		switch {
		case ran && !r.Started.Before(since):
			g.State, g.Run, since = r.State, r, r.Started
		case st.When != nil && t.Known && !st.When.Has(t):
			g.State = Skipped
		case i > 0 && ready && (st.Start == Ask || st.Start == Auto && s.Careful(f.ID, t.Key)):
			g.State = Approve
		}
		if g.State != Skipped {
			ready = g.State == Done
		}
		p.Stages = append(p.Stages, g)
	}
	for _, r := range s.Report {
		if r.Flow == f.ID && r.Ticket == t.Key {
			p.report(r)
		}
	}
	return p
}

// report puts in what the status command says, which wins over a run of
// claudia's unless that run is newer.
func (p *Progress) report(r Reported) {
	if r.State == Waiting && r.Who != "" {
		r.State, r.Ask = Elsewhere, strings.TrimSuffix("waits for "+r.Who+": "+r.Ask, ": ")
	}
	run := Run{Ticket: r.Ticket, Flow: r.Flow, Step: r.Step, State: r.State, Text: r.Ask, Started: r.Since, Updated: r.Since}
	if r.State == Done || r.State == Failed {
		run.Finished = r.Since
	}
	i := slices.IndexFunc(p.Stages, func(g Stage) bool { return g.Step.Name == r.Step })
	if i < 0 {
		p.Stages = append(p.Stages, Stage{Step: Step{Name: r.Step, Start: Manual, Posts: Ask}, State: r.State, Run: run, URL: r.URL})
		return
	}
	g := &p.Stages[i]
	if g.Run.ID != 0 {
		if g.Run.Updated.After(r.Since) {
			return
		}
		run.ID, run.Session, run.Dir, run.By, run.Started = g.Run.ID, g.Run.Session, g.Run.Dir, g.Run.By, g.Run.Started
	}
	g.State, g.Run, g.URL = r.State, run, r.URL
}

// Started: something has run on the ticket.
func (p Progress) Started() bool {
	return slices.ContainsFunc(p.Stages, func(g Stage) bool { return g.State != Todo && g.State != Skipped })
}

// Next is the step the ticket is at: the first not done. ok is false when all
// are.
func (p Progress) Next() (int, bool) {
	i := slices.IndexFunc(p.Stages, func(g Stage) bool { return g.State != Done && g.State != Skipped })
	return i, i >= 0
}

// At is the stage the ticket is at, the last one when it's finished.
func (p Progress) At() Stage {
	if i, ok := p.Next(); ok {
		return p.Stages[i]
	}
	if len(p.Stages) == 0 {
		return Stage{}
	}
	return p.Stages[len(p.Stages)-1]
}

func (p Progress) Finished() bool {
	_, more := p.Next()
	return !more && len(p.Stages) > 0
}

// NeedsYou: the ticket is stuck until you do something.
func (p Progress) NeedsYou() bool {
	return !p.Finished() && slices.Contains([]string{Waiting, Failed, Approve}, p.At().State)
}

// LastDir is where the newest run before or at step i worked.
func (p Progress) LastDir(i int) string {
	for ; i >= 0; i-- {
		if d := p.Stages[i].Run.Dir; d != "" {
			return d
		}
	}
	return ""
}

// Pending is what the ticket waits on you for, in a line, and since when.
func (p Progress) Pending() (text string, since time.Time, ok bool) {
	if !p.NeedsYou() {
		return "", time.Time{}, false
	}
	g := p.At()
	switch g.State {
	case Waiting:
		return g.Step.Name + " asks: " + g.Run.Text, g.Run.Updated, true
	case Failed:
		return g.Step.Name + " failed: " + g.Run.Text, g.Run.Updated, true
	}
	text = "start " + g.Step.Name + "?"
	if prev, ok := p.Before(); ok {
		since = prev.Run.Finished
		if prev.Run.Text != "" {
			text += " " + prev.Step.Name + ": " + prev.Run.Text
		}
	}
	return text, since, true
}

// Before is the last done step ahead of the one the ticket is at.
func (p Progress) Before() (Stage, bool) {
	i, more := p.Next()
	if !more {
		i = len(p.Stages)
	}
	for i--; i >= 0; i-- {
		if p.Stages[i].State == Done {
			return p.Stages[i], true
		}
	}
	return Stage{}, false
}

// PendingID names what the ticket waits for, so a new question is told from
// one you've seen.
func (p Progress) PendingID() string {
	text, _, _ := p.Pending()
	h := fnv.New32a()
	_, _ = h.Write([]byte(text))
	g := p.At()
	return fmt.Sprintf("flow:%s:%s:%s:%d:%s:%x", p.Flow.ID, p.Ticket, g.Step.Name, g.Round, g.State, h.Sum32())
}

// Tickets are those with runs or reports in the flow, newest first.
func (s State) Tickets(flow string) []string {
	at := map[string]time.Time{}
	var keys []string
	note := func(key string, t time.Time) {
		if _, ok := at[key]; !ok {
			keys = append(keys, key)
		}
		if t.After(at[key]) {
			at[key] = t
		} else if at[key].IsZero() {
			at[key] = t
		}
	}
	for _, r := range s.Runs {
		if r.Flow == flow {
			note(r.Ticket, r.Started)
		}
	}
	for _, r := range s.Report {
		if r.Flow == flow {
			note(r.Ticket, r.Since)
		}
	}
	slices.SortStableFunc(keys, func(a, b string) int { return at[b].Compare(at[a]) })
	return keys
}
