package watch

import (
	"testing"
	"time"

	"github.com/MartyJRE/claudia/internal/claude"
	"github.com/MartyJRE/claudia/internal/config"
)

func TestReconfigure(t *testing.T) {
	store := claude.NewStore(nil, time.Hour)
	for _, c := range []struct {
		name     string
		now      config.Config
		moved    bool
		baseline [3]bool
	}{
		{"tabs", config.Config{Tabs: []string{"Inbox"}}, false, [3]bool{true, true, true}},
		{"project", config.Config{JiraProject: "NEW"}, true, [3]bool{true, true, true}},
		{"profiles", config.Config{Profiles: map[string]string{"work": "/w"}}, false, [3]bool{false, true, true}},
		{"gitlab", config.Config{GitLabHost: "gitlab.new.io"}, true, [3]bool{true, false, true}},
		{"jira", config.Config{AtlassianURL: "https://new.atlassian.net"}, true, [3]bool{true, true, false}},
	} {
		w := &watcher{store: store, baseline: [3]bool{true, true, true}}
		if moved := w.reconfigure(config.Config{}, c.now); moved != c.moved || w.baseline != c.baseline {
			t.Errorf("%s: moved %v baseline %v", c.name, moved, w.baseline)
		}
		if fresh := w.store != store; fresh != (c.name == "profiles") {
			t.Errorf("%s: new store %v", c.name, fresh)
		}
	}
}
