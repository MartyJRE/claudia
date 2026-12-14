package ui

import (
	"reflect"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/MartyJRE/claudia/internal/atlassian"
	"github.com/MartyJRE/claudia/internal/claude"
	"github.com/MartyJRE/claudia/internal/config"
	"github.com/MartyJRE/claudia/internal/teams"
)

// checkConfig takes in a config.json that changed while claudia runs.
func (m *Model) checkConfig() tea.Cmd {
	old := getConfig()
	changed, err := reloadConfig()
	if err != nil {
		m.setFlash("config.json not reloaded: "+err.Error(), true)
		m.flashAt = time.Now().Add(20 * time.Second)
		return nil
	}
	if !changed {
		return nil
	}
	if s := m.settings; s != nil && s.changes() == 0 {
		if f, err := config.Raw(); err == nil {
			s.orig, s.draft = f, f
		}
	}
	m.setFlash("config reloaded", false)
	return m.applyConfig(old, getConfig())
}

// applyConfig rebuilds what was made from the settings that differ. The rest is
// read from the config whenever it's needed.
func (m *Model) applyConfig(old, now config.Config) tea.Cmd {
	m.loadKeys()
	m.configGen++
	refetch := func(srcs ...source) {
		for _, s := range srcs {
			m.fetchedAt[s] = time.Time{}
		}
	}
	if !reflect.DeepEqual(old.Profiles, now.Profiles) {
		m.store = claude.NewStore(claude.DefaultProfiles(), sessionsFor)
		m.usageScanner = claude.NewUsageScanner(m.store.Profiles, usageDays)
		m.usageAt = time.Time{}
	}
	if old.AtlassianURL != now.AtlassianURL {
		m.atl, m.atlErr = atlassian.New()
		m.pastTickets = nil
		refetch(srcJira, srcConfluence)
	}
	if old.JiraProject != now.JiraProject {
		refetch(srcJira)
	}
	if old.GitLabHost != now.GitLabHost {
		refetch(srcGitlab, srcTeams)
	}
	if !reflect.DeepEqual(old.Teams, now.Teams) {
		if m.tm, _ = newTeams(); m.tm == nil {
			m.teams = teams.Snapshot{}
		}
		refetch(srcTeams)
	}
	if old.Vault != now.Vault || old.VaultProjects != now.VaultProjects {
		m.vault, m.vaultNotes, m.vaultAt = newVault(), nil, time.Time{}
	}
	if old.CodeRoot != now.CodeRoot || old.WorkDir != now.WorkDir {
		refetch(srcRepos)
	}
	m.reindex()
	return tea.Batch(m.refreshStale(), m.refreshVault(), m.maybeUsage())
}

func (m *Model) loadKeys() {
	var problems []string
	m.km, problems = newKeymap(getConfig().Keys)
	if len(problems) > 0 {
		m.setFlash("config keys: "+strings.Join(problems, "; "), true)
		m.flashAt = time.Now().Add(20 * time.Second)
	}
}
