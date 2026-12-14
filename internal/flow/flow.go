// Package flow has the workflows plugged into claudia: what they are, where a
// ticket stands in one, and which step may start.
package flow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/MartyJRE/claudia/internal/config"
)

// How a step starts once the one before it is done.
const (
	Manual = "manual"
	Ask    = "ask"
	Auto   = "auto"
)

// Never is a step that posts nothing; Ask and Auto are the other ways.
const Never = "never"

const (
	defaultMaxRunning = 1
	defaultMaxUsage   = 80
)

// Flow is one file in the workflows dir.
type Flow struct {
	ID    string `json:"-"` // the file's name without .json
	Label string `json:"label"`
	Match *Match `json:"match"`
	// Queue is the JQL of the tickets waiting to be taken.
	Queue string `json:"queue"`
	// MaxRunning and MaxUsage (percent of the plan) hold back automatic starts.
	MaxRunning *int `json:"max_running"`
	MaxUsage   *int `json:"max_usage"`
	// Dir is where the steps run; without it they ask for a repo.
	Dir     string `json:"dir"`
	Profile string `json:"profile"`
	// Launcher runs in claude's place, with claude's arguments after its own.
	Launcher []string `json:"launcher"`
	Steps    []Step   `json:"steps"`
	// Status prints the state of runs claudia didn't start, as JSON.
	Status []string `json:"status"`
	Mark   Mark     `json:"mark"`
}

type Step struct {
	Name           string `json:"name"`
	Start          string `json:"start"`
	Posts          string `json:"posts"`
	When           *Match `json:"when"`
	Prompt         string `json:"prompt"`
	PermissionMode string `json:"permission_mode"`
}

// Match is met when every list it sets has the ticket's value, or one of its
// labels.
type Match struct {
	Labels   []string `json:"labels"`
	Types    []string `json:"types"`
	Statuses []string `json:"statuses"`
}

// Ticket is what a Match looks at. Known is false when claudia hasn't read the
// ticket from Jira.
type Ticket struct {
	Key, Type, Status string
	Labels            []string
	Known             bool
	Closed            bool
}

func (m *Match) Has(t Ticket) bool {
	if m == nil {
		return true
	}
	has := func(want []string, got ...string) bool {
		return len(want) == 0 || slices.ContainsFunc(want, func(w string) bool {
			return slices.ContainsFunc(got, func(g string) bool { return strings.EqualFold(w, g) })
		})
	}
	return t.Known && has(m.Labels, t.Labels...) && has(m.Types, t.Type) && has(m.Statuses, t.Status)
}

func (f Flow) Running() int {
	if f.MaxRunning == nil {
		return defaultMaxRunning
	}
	return *f.MaxRunning
}

func (f Flow) Usage() int {
	if f.MaxUsage == nil {
		return defaultMaxUsage
	}
	return *f.MaxUsage
}

// Dir is where workflows are dropped in.
func Dir() string { return filepath.Join(filepath.Dir(config.Path()), "workflows") }

var (
	mu    sync.Mutex
	seen  map[string][]byte // nil until first read
	flows []Flow
	// untold is the first read's error, for the next Reload to tell.
	untold error
)

// All is the workflows as last read, by label.
func All() []Flow {
	mu.Lock()
	first := seen == nil
	mu.Unlock()
	if first {
		_, err := Reload()
		mu.Lock()
		untold = err
		mu.Unlock()
	}
	mu.Lock()
	defer mu.Unlock()
	return flows
}

func Get(id string) (Flow, bool) {
	all := All()
	if i := slices.IndexFunc(all, func(f Flow) bool { return f.ID == id }); i >= 0 {
		return all[i], true
	}
	return Flow{}, false
}

// Reload reads the dir again and says whether anything changed. A file with a
// mistake is left out, and its error told once.
func Reload() (bool, error) {
	files := map[string][]byte{}
	paths, _ := filepath.Glob(filepath.Join(Dir(), "*.json"))
	for _, p := range paths {
		if b, err := os.ReadFile(p); err == nil {
			files[p] = b
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if seen != nil && len(files) == len(seen) && !slices.ContainsFunc(paths, func(p string) bool {
		old, ok := seen[p]
		return !ok || !bytes.Equal(old, files[p])
	}) {
		err := untold
		untold = nil
		return false, err
	}
	seen, untold = files, nil
	flows = nil
	var errs []error
	for _, p := range paths {
		f, err := parse(files[p])
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", filepath.Base(p), err))
			continue
		}
		f.ID = strings.TrimSuffix(filepath.Base(p), ".json")
		flows = append(flows, f)
	}
	slices.SortStableFunc(flows, func(a, b Flow) int { return strings.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label)) })
	return true, errors.Join(errs...)
}

func parse(b []byte) (Flow, error) {
	var f Flow
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&f); err != nil {
		return f, err
	}
	if strings.TrimSpace(f.Label) == "" {
		return f, errors.New("label is missing")
	}
	if len(f.Steps) == 0 && f.Queue == "" && len(f.Status) == 0 {
		return f, errors.New("it needs steps, a queue or a status command")
	}
	f.Dir = home(f.Dir)
	if f.Dir != "" && !filepath.IsAbs(f.Dir) {
		return f, errors.New("dir must start with / or ~/")
	}
	f.Launcher, f.Status = f.command(f.Launcher), f.command(f.Status)
	names := map[string]bool{}
	for i := range f.Steps {
		s := &f.Steps[i]
		if s.Name == "" || s.Prompt == "" {
			return f, fmt.Errorf("step %d needs a name and a prompt", i+1)
		}
		if names[s.Name] {
			return f, fmt.Errorf("two steps are named %q", s.Name)
		}
		names[s.Name] = true
		if s.Start == "" {
			s.Start = Manual
		}
		if s.Posts == "" {
			s.Posts = Ask
		}
		if !slices.Contains([]string{Manual, Ask, Auto}, s.Start) {
			return f, fmt.Errorf("step %q: start is manual, ask or auto, not %q", s.Name, s.Start)
		}
		if !slices.Contains([]string{Never, Ask, Auto}, s.Posts) {
			return f, fmt.Errorf("step %q: posts is never, ask or auto, not %q", s.Name, s.Posts)
		}
	}
	return f, nil
}

// command finds the program: next to the workflow files, else in the flow's
// dir when it's a relative path, else on PATH.
func (f Flow) command(argv []string) []string {
	if len(argv) == 0 {
		return nil
	}
	out := slices.Clone(argv)
	p := home(out[0])
	if !filepath.IsAbs(p) {
		if here := filepath.Join(Dir(), p); executable(here) {
			p = here
		} else if f.Dir != "" && strings.Contains(p, "/") {
			p = filepath.Join(f.Dir, p)
		}
	}
	out[0] = p
	return out
}

func executable(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

func home(p string) string {
	if !strings.HasPrefix(p, "~/") {
		return p
	}
	h, _ := os.UserHomeDir()
	return filepath.Join(h, p[2:])
}
