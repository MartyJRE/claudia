package flow

import (
	"fmt"
	"slices"

	"github.com/MartyJRE/claudia/internal/claude"
	"github.com/MartyJRE/claudia/internal/launch"
)

// Start is what a step's session is started from.
type Start struct {
	Flow    Flow
	Step    int
	Round   int // the round to claim; 0 takes the next one
	Ticket  string
	Name    string // the session's
	Dir     string
	Profile claude.Profile
	Brief   string // where the ticket's description was exported
	MyName  string // for the mark
	By      string
}

// Prepare claims the step and returns the session to launch for it.
func (s *Store) Prepare(st Start) (launch.Spec, error) {
	step := st.Flow.Steps[st.Step]
	sp, id := launch.New(st.Dir, st.Profile, st.Name, step.Fill(st.Ticket, st.Brief))
	run, err := s.Start(Run{Ticket: st.Ticket, Flow: st.Flow.ID, Step: step.Name, Round: st.Round, Session: id, Dir: st.Dir, By: st.By})
	if err != nil {
		return sp, err
	}
	return sp.AsStep(run.ID, st.Flow.Launcher, step.PermissionMode, Note(st.Flow, st.Step, st.Ticket, st.MyName, launch.Self())), nil
}

// ProfileIn is the flow's profile, or the one the dir calls for.
func (f Flow) ProfileIn(dir string, profiles []claude.Profile) (claude.Profile, error) {
	if f.Profile == "" {
		return launch.ProfileFor(dir, profiles), nil
	}
	i := slices.IndexFunc(profiles, func(p claude.Profile) bool { return p.Name == f.Profile })
	if i < 0 {
		return claude.Profile{}, fmt.Errorf("%s: there's no Claude profile named %q", f.Label, f.Profile)
	}
	return profiles[i], nil
}
