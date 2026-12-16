package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/MartyJRE/claudia/internal/launch"
	"github.com/MartyJRE/claudia/internal/state"
	"github.com/MartyJRE/claudia/internal/tmux"
)

// launchedFile maps sessions started with `ctl launch` to the session that
// launched them.
const launchedFile = "launched.json"

type LaunchOpts struct {
	Dir, Name, Prompt string
	Go                bool
}

type Launched struct {
	SessionID  string `json:"session_id"`
	Name       string `json:"name"`
	Dir        string `json:"dir"`
	Profile    string `json:"profile"`
	Target     string `json:"tmux_target"`
	LaunchedBy string `json:"launched_by,omitempty"`
}

// Launch opens a claudia session for another Claude session, in the background
// unless o.Go. A session launched this way can't launch more.
func Launch(o LaunchOpts) (Launched, error) {
	dir, err := filepath.Abs(o.Dir)
	if err != nil {
		return Launched{}, err
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return Launched{}, fmt.Errorf("no directory %s", o.Dir)
	}
	if !tmuxRunning() {
		return Launched{}, errors.New("tmux isn't running")
	}
	if !hasTmuxSession(tmux.Home) {
		return Launched{}, errors.New("claudia isn't running (start it with claudia)")
	}
	launched := map[string]string{}
	state.Load(launchedFile, &launched)
	m := Headless()
	parent, inSession := m.CurrentSession()
	_, wasLaunched := launched[parent.ID]
	if os.Getenv(launch.LaunchedByEnv) != "" || inSession && wasLaunched {
		return Launched{}, errors.New("this session was itself launched by another session, so it can't launch more; ask the user to start it from claudia")
	}

	name := o.Name
	if name == "" {
		name = filepath.Base(dir)
	}
	sp, id := launch.New(dir, launch.ProfileFor(dir, m.store.Profiles), name, o.Prompt)
	sp.Kind = "launched"
	out := Launched{SessionID: id, Name: name, Dir: dir, Profile: sp.Profile.Name}
	if inSession {
		sp = sp.FromSession(parent.ID, parent.Name())
		out.LaunchedBy = parent.ID
	} else {
		sp.Env = append(sp.Env, launch.LaunchedByEnv+"=shell")
	}
	// Recorded first, so a resumed session that lost the variable is still known.
	launched[id] = out.LaunchedBy
	if err := state.Save(launchedFile, launched); err != nil {
		return Launched{}, err
	}
	sp = m.colored(sp, nil)
	if out.Target, err = startSession(sp); err != nil {
		delete(launched, id)
		_ = state.Save(launchedFile, launched)
		return Launched{}, err
	}
	if o.Go {
		if err := switchClient(out.Target); err != nil {
			return out, fmt.Errorf("started %s but couldn't switch to it: %w", out.Target, err)
		}
	}
	return out, nil
}
