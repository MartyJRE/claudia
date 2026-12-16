package ui

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/MartyJRE/claudia/internal/claude"
	"github.com/MartyJRE/claudia/internal/launch"
	"github.com/MartyJRE/claudia/internal/state"
	"github.com/MartyJRE/claudia/internal/tmux"
)

// launchSetup puts the caller in session "parent" in pane %5, with tmux and
// claudia running, and captures what would be started.
func launchSetup(t *testing.T) *[]launch.Spec {
	t.Helper()
	isolateShell(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv(launch.LaunchedByEnv, "")
	t.Setenv("TMUX_PANE", "%5")
	fakeSessions(t, []claude.Session{{ID: "parent", Live: &claude.Live{PID: 10, Cwd: "/code/messaging"}}},
		map[int]tmux.Pane{10: {ID: "%5", Session: "messaging", Window: "1"}}, nil)
	fake(t, &tmuxRunning, func() bool { return true })
	fake(t, &hasTmuxSession, func(s string) bool { return s == tmux.Home })
	var started []launch.Spec
	fake(t, &startSession, func(sp launch.Spec) (string, error) {
		started = append(started, sp)
		return "claudia-dev:4", nil
	})
	return &started
}

func TestLaunchFull(t *testing.T) {
	started := launchSetup(t)
	dir := t.TempDir()
	prompt := "Fix the \"teams\" thing in `claudia`.\nIt's here: $HOME and 'quotes'\n```go\nx := `y`\n```\n"
	out, err := Launch(LaunchOpts{Dir: dir, Name: "claudia: mentions", Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	if len(*started) != 1 {
		t.Fatalf("started %d", len(*started))
	}
	sp := (*started)[0]
	if got := sp.Args[len(sp.Args)-1]; got != prompt {
		t.Errorf("the prompt arrives as is: %q", got)
	}
	if sp.Dir != dir || sp.Name != "claudia: mentions" || sp.Kind != "launched" || sp.ID != out.SessionID || sp.Color == "" {
		t.Errorf("spec %+v", sp)
	}
	for _, a := range sp.Args {
		if strings.Contains(a, "--permission-mode") || strings.Contains(a, "dangerously") || a == "--allowedTools" {
			t.Errorf("no permission flags: %q", sp.Args)
		}
	}
	if i := slices.Index(sp.Args, "--append-system-prompt"); i < 0 || !strings.Contains(sp.Args[i+1], `another Claude session, "parent" (parent)`) ||
		!strings.Contains(sp.Args[i+1], "ctl here") {
		t.Errorf("the system prompt says who launched it, next to the usual hint: %q", sp.Args)
	}
	if !slices.Contains(sp.Env, launch.LaunchedByEnv+"=parent") {
		t.Errorf("env %v", sp.Env)
	}
	b, _ := json.Marshal(out)
	want := `{"session_id":"` + out.SessionID + `","name":"claudia: mentions","dir":"` + dir + `","profile":"` + sp.Profile.Name + `","tmux_target":"claudia-dev:4","launched_by":"parent"}`
	if string(b) != want {
		t.Errorf("json %s\nwant %s", b, want)
	}
	launched := map[string]string{}
	if state.Load(launchedFile, &launched); launched[out.SessionID] != "parent" {
		t.Errorf("recorded %v", launched)
	}

	// The launched session, resumed without the variable, still can't launch.
	t.Setenv("TMUX_PANE", "%6")
	fakeSessions(t, []claude.Session{{ID: out.SessionID, Live: &claude.Live{PID: 11, Cwd: dir}}},
		map[int]tmux.Pane{11: {ID: "%6", Session: "claudia-dev", Window: "4"}}, nil)
	if _, err := Launch(LaunchOpts{Dir: dir}); err == nil || !strings.Contains(err.Error(), "can't launch more") {
		t.Errorf("nested launch by record: %v", err)
	}
	t.Setenv("TMUX_PANE", "%5")
	t.Setenv(launch.LaunchedByEnv, "parent")
	if _, err := Launch(LaunchOpts{Dir: dir}); err == nil || !strings.Contains(err.Error(), "can't launch more") {
		t.Errorf("nested launch by env: %v", err)
	}
	if len(*started) != 1 {
		t.Error("nothing more started")
	}
}

func TestLaunchFailuresFull(t *testing.T) {
	started := launchSetup(t)
	dir := t.TempDir()
	if _, err := Launch(LaunchOpts{Dir: dir + "/nope"}); err == nil || !strings.Contains(err.Error(), "no directory") {
		t.Errorf("missing dir: %v", err)
	}
	fake(t, &hasTmuxSession, func(string) bool { return false })
	if _, err := Launch(LaunchOpts{Dir: dir}); err == nil || !strings.Contains(err.Error(), "claudia isn't running") {
		t.Errorf("no claudia: %v", err)
	}
	fake(t, &tmuxRunning, func() bool { return false })
	if _, err := Launch(LaunchOpts{Dir: dir}); err == nil || !strings.Contains(err.Error(), "tmux isn't running") {
		t.Errorf("no tmux: %v", err)
	}
	if len(*started) != 0 {
		t.Error("nothing started")
	}

	fake(t, &tmuxRunning, func() bool { return true })
	fake(t, &hasTmuxSession, func(string) bool { return true })
	fake(t, &startSession, func(launch.Spec) (string, error) { return "", errors.New("tmux said no") })
	if _, err := Launch(LaunchOpts{Dir: dir}); err == nil || err.Error() != "tmux said no" {
		t.Errorf("start failing: %v", err)
	}
	launched := map[string]string{}
	if state.Load(launchedFile, &launched); len(launched) != 0 {
		t.Errorf("a failed start leaves no record: %v", launched)
	}

	// From a plain shell: no parent, but the new session still can't launch more.
	t.Setenv("TMUX_PANE", "")
	var sp launch.Spec
	fake(t, &startSession, func(s launch.Spec) (string, error) { sp = s; return "x:1", nil })
	fake(t, &switchClient, func(target string) error {
		if target != "x:1" {
			t.Errorf("switch to %s", target)
		}
		return nil
	})
	out, err := Launch(LaunchOpts{Dir: dir, Go: true})
	if err != nil || out.LaunchedBy != "" || out.Name != dir[strings.LastIndex(dir, "/")+1:] || !slices.Contains(sp.Env, launch.LaunchedByEnv+"=shell") {
		t.Errorf("from a shell: %+v %v %v", out, err, sp.Env)
	}
	if i := slices.Index(sp.Args, "--append-system-prompt"); strings.Contains(sp.Args[i+1], "another Claude session") || sp.Args[len(sp.Args)-1] == "" {
		t.Errorf("no handover note and no empty prompt: %q", sp.Args)
	}
}
