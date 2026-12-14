package flow

import (
	"fmt"
	"slices"
	"time"
)

// Wanted is what Jira is asked for on the workflows' behalf: their queues by
// flow, and the tickets on their way through one lately.
func (s State) Wanted(flows []Flow) (queues map[string]string, keys []string) {
	queues = map[string]string{}
	for _, f := range flows {
		if f.Queue != "" {
			queues[f.ID] = f.Queue
		}
	}
	note := func(flow, key string, at time.Time) {
		if time.Since(at) < 30*24*time.Hour && !slices.Contains(keys, key) &&
			slices.ContainsFunc(flows, func(f Flow) bool { return f.ID == flow }) {
			keys = append(keys, key)
		}
	}
	for _, r := range s.Runs {
		note(r.Flow, r.Ticket, r.Started)
	}
	for _, r := range s.Report {
		note(r.Flow, r.Ticket, r.Since)
	}
	return queues, keys
}

// Load is how much a flow has going: tickets with a step running, and tickets
// under way at all. A closed ticket isn't under way.
func (s State) Load(f Flow, ticket func(key string) Ticket) (running, underWay int) {
	for _, key := range s.Tickets(f.ID) {
		t := ticket(key)
		p := s.Progress(f, t)
		if p.Finished() || !p.Started() || t.Closed {
			continue
		}
		underWay++
		if p.At().State == Running {
			running++
		}
	}
	return running, underWay
}

// Room is what an automatic start is measured against.
type Room struct {
	Running, UnderWay int
	// Usage is the percent of the plan used, -1 when claudia can't tell.
	Usage float64
}

// Decision is whether the ticket's next step may start on its own, and if not,
// why.
type Decision struct {
	OK    bool
	Step  int
	Round int // the one to claim
	Why   string
}

// May decides on an automatic start. The ticket's first step starts on its own
// only when the flow takes tickets from its queue by itself.
func (s State) May(f Flow, t Ticket, queued bool, room Room) Decision {
	p := s.Progress(f, t)
	i, more := p.Next()
	if !more || i >= len(f.Steps) {
		return Decision{Why: "nothing left to start"}
	}
	g := p.Stages[i]
	d := Decision{Step: i, Round: g.Round + 1}
	_, after := p.Before()
	switch {
	case g.State != Todo || g.Step.Start != Auto:
		d.Why = "not an automatic step"
	case t.Closed:
		d.Why = "the ticket is closed"
	case s.Paused():
		d.Why = "automatic starts are paused"
	case !after && (!queued || f.Steps[0].Start != Auto || s.Careful(f.ID, t.Key)):
		d.Why = "you start the first step"
	case !after && room.UnderWay >= f.Running():
		d.Why = fmt.Sprintf("%d under way, the limit is %d", room.UnderWay, f.Running())
	case room.Running >= f.Running():
		d.Why = fmt.Sprintf("%d running, the limit is %d", room.Running, f.Running())
	case f.Usage() < 100 && room.Usage < 0:
		d.Why = "plan usage isn't known"
	case f.Usage() < 100 && room.Usage >= float64(f.Usage()):
		d.Why = fmt.Sprintf("plan usage is %.0f%%, the limit is %d%%", room.Usage, f.Usage())
	default:
		d.OK = true
	}
	return d
}
