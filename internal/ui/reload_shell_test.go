package ui

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/MartyJRE/claudia/internal/config"
	"github.com/MartyJRE/claudia/internal/teams"
	"github.com/MartyJRE/claudia/internal/vault"
)

// changeConfigShell edits the config the way a saved config.json would.
func changeConfigShell(t *testing.T, m *Model, edit func(*config.Config)) tea.Cmd {
	t.Helper()
	fake(t, &reloadConfig, func() (bool, error) {
		withConfig(t, edit)
		return true, nil
	})
	return m.checkConfig()
}

func TestReloadTabsAndKeysShell(t *testing.T) {
	m := newModelShell(t)
	m.switchView(vJira)
	store := m.store
	changeConfigShell(t, m, func(c *config.Config) {
		c.Tabs = []string{"Usage", "Sessions"}
		c.Keys = map[string]config.KeyList{"global.next_view": {"Z"}}
	})
	if m.flash != "config reloaded" {
		t.Errorf("flash %q", m.flash)
	}
	m.Update(flashMsg{text: "x"})
	if m.view != vUsage {
		t.Errorf("a tab that's gone gives way: %s", viewNames[m.view])
	}
	if pressShell(m, "Z"); m.view != vSessions {
		t.Errorf("the new key: %s", viewNames[m.view])
	}
	if m.store != store {
		t.Error("the sessions start over for a change of tabs")
	}

	changeConfigShell(t, m, func(c *config.Config) { c.Keys = map[string]config.KeyList{"nope": {"w"}} })
	if !m.flashErr || !strings.Contains(m.flash, "unknown key action nope") {
		t.Errorf("a bad key: %q", m.flash)
	}
}

func TestReloadRebuildsShell(t *testing.T) {
	m := newModelShell(t)
	t.Setenv("ATLASSIAN_EMAIL", "me@example.com")
	t.Setenv("ATLASSIAN_API_TOKEN", "tok")
	fake(t, &newTeams, func() (*teams.Client, error) { return nil, teams.ErrUnconfigured })
	m.teams.Waiting = []teams.Waiting{{}}
	m.pastTickets = map[string]pastTicket{"ABC-1": {}}
	m.vaultNotes = []vault.Note{{}}
	store := m.store
	for s := range m.fetchedAt {
		m.fetchedAt[s] = time.Now()
	}
	cmd := changeConfigShell(t, m, func(c *config.Config) {
		c.Profiles = map[string]string{"work": t.TempDir()}
		c.AtlassianURL, c.JiraProject, c.GitLabHost = "https://new.atlassian.net", "NEW", "gitlab.new.io"
		c.Teams.Tenant = "other"
		c.Vault, c.CodeRoot = t.TempDir(), t.TempDir()
	})
	if cmd == nil || !m.busy[srcGitlab] || !m.busy[srcJira] || !m.busy[srcConfluence] || !m.busy[srcRepos] {
		t.Errorf("what moved is fetched again: %v", m.busy)
	}
	if m.store == store || m.pastTickets != nil || len(m.teams.Waiting) != 0 || m.vaultNotes != nil {
		t.Error("something of the old setup is left")
	}

	// An answer asked for before the change is dropped and asked for again.
	old := m.jira.FetchedAt
	m.Update(fetched{src: srcJira, data: m.jira, gen: m.configGen - 1})
	if m.busy[srcJira] || !m.fetchedAt[srcJira].IsZero() || !m.jira.FetchedAt.Equal(old) {
		t.Error("an old answer is taken in")
	}
}

func TestReloadBrokenShell(t *testing.T) {
	m := newModelShell(t)
	fake(t, &reloadConfig, func() (bool, error) { return false, errors.New("tabs: \"Bored\" isn't one of") })
	m.updateAt = time.Now()
	m.Update(tickMsg(time.Now()))
	if !m.flashErr || !strings.Contains(m.flash, `config.json not reloaded: tabs: "Bored"`) || m.configGen != 0 {
		t.Errorf("flash %q gen %d", m.flash, m.configGen)
	}
}

func TestReloadUnderSettingsShell(t *testing.T) {
	m := settingsModelShell(t, `{"work_dir": "Job"}`)
	write := func(s string) {
		if err := os.WriteFile(config.Path(), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"work_dir": "Corp"}`)
	changeConfigShell(t, m, func(*config.Config) {})
	if got, _ := m.settings.str("work_dir"); got != "Corp" {
		t.Errorf("an open page follows the file: %q", got)
	}
	cursorToShell(t, m, "rounded_pills")
	pressShell(m, "enter")
	write(`{"work_dir": "Third"}`)
	changeConfigShell(t, m, func(*config.Config) {})
	if got, _ := m.settings.str("work_dir"); got != "Corp" || m.settings.changes() != 1 {
		t.Errorf("unsaved changes stay: %q", got)
	}
}
