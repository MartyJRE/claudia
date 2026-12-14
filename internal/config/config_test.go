package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fresh(t *testing.T, file string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	for _, k := range []string{"CLAUDIA_GITLAB_HOST", "ATLASSIAN_BASE_URL", "CLAUDIA_JIRA_PROJECT", "CLAUDIA_CODE_ROOT", "CLAUDIA_PREFER", "CLAUDIA_JIRA_KEYS"} {
		t.Setenv(k, "")
	}
	// Keeps Get from asking a real glab for its host.
	t.Setenv("PATH", "")
	if file != "" {
		p := Path()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	reset := func() { loaded, cfg, seen = false, Config{}, nil }
	reset()
	t.Cleanup(reset)
	return home
}

func TestPath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/x")
	if got := Path(); got != "/x/claudia/config.json" {
		t.Errorf("got %s", got)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "/h")
	if got := Path(); got != "/h/.config/claudia/config.json" {
		t.Errorf("got %s", got)
	}
}

func TestGitLabHostFromGlab(t *testing.T) {
	fresh(t, "")
	bin := t.TempDir()
	glab := "#!/bin/sh\n[ \"$*\" = \"config get host\" ] && printf ' gitlab.acme.io\\n'\n"
	if err := os.WriteFile(filepath.Join(bin, "glab"), []byte(glab), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	if got := Get().GitLabHost; got != "gitlab.acme.io" {
		t.Errorf("got %q", got)
	}
}

func TestDefaults(t *testing.T) {
	home := fresh(t, "")
	c := Get()
	if c.GitLabHost != "gitlab.com" || c.VaultProjects != "01 - Projects" || c.WorkProfile != "work" || c.WorkDir != "Work" {
		t.Errorf("defaults: %+v", c)
	}
	if c.CodeRoot != filepath.Join(home, "Documents", "Code") || c.AssistantDir != c.CodeRoot {
		t.Errorf("code root %s, assistant dir %s", c.CodeRoot, c.AssistantDir)
	}
	if c.BriefEvery != 2*time.Hour {
		t.Errorf("brief every %v", c.BriefEvery)
	}
	if c.ReviewPrompt != defaultReviewPrompt || c.AnalysisPrompt != defaultAnalysisPrompt || c.ImplementationPrompt != defaultImplementationPrompt {
		t.Error("default prompts")
	}
	if len(c.TicketKeys) != 0 || !c.RoundedPills() || !c.Animations() {
		t.Errorf("keys %v rounded %v animations %v", c.TicketKeys, c.RoundedPills(), c.Animations())
	}
}

func TestFile(t *testing.T) {
	home := fresh(t, `{
		"gitlab_host": "git.acme.io",
		"atlassian_url": "https://acme.atlassian.net/",
		"jira_project": "PAY",
		"code_root": "~/src",
		"assistant_dir": "~/src/Work/mono",
		"profiles": {"work": "~/.claude-work", "abs": "/opt/claude"},
		"vault": "~/Notes",
		"brief_every": "30m",
		"review_prompt": "look at {urls}",
		"keys": {"sessions.close": "ctrl+w", "sessions.kill": ["K", "ctrl+k"]},
		"rounded_pills": false,
		"animations": false
	}`)
	c := Get()
	if c.GitLabHost != "git.acme.io" || c.AtlassianURL != "https://acme.atlassian.net" {
		t.Errorf("hosts: %q %q", c.GitLabHost, c.AtlassianURL)
	}
	if len(c.TicketKeys) != 1 || c.TicketKeys[0] != "PAY" {
		t.Errorf("ticket keys %v", c.TicketKeys)
	}
	if c.CodeRoot != filepath.Join(home, "src") || c.Vault != filepath.Join(home, "Notes") || c.AssistantDir != filepath.Join(home, "src", "Work", "mono") {
		t.Errorf("paths: %s %s %s", c.CodeRoot, c.Vault, c.AssistantDir)
	}
	if c.Profiles["work"] != filepath.Join(home, ".claude-work") || c.Profiles["abs"] != "/opt/claude" {
		t.Errorf("profiles %v", c.Profiles)
	}
	if c.BriefEvery != 30*time.Minute || c.ReviewPrompt != "look at {urls}" {
		t.Errorf("brief %v review %q", c.BriefEvery, c.ReviewPrompt)
	}
	if k := c.Keys["sessions.kill"]; len(k) != 2 || k[1] != "ctrl+k" || len(c.Keys["sessions.close"]) != 1 {
		t.Errorf("keys %v", c.Keys)
	}
	if c.RoundedPills() || c.Animations() {
		t.Error("rounded_pills or animations false ignored")
	}
}

func TestEnvOverridesFile(t *testing.T) {
	fresh(t, `{"gitlab_host": "file.io", "jira_project": "PAY", "code_root": "/file", "work_dir": "Job"}`)
	t.Setenv("CLAUDIA_GITLAB_HOST", "env.io")
	t.Setenv("ATLASSIAN_BASE_URL", "https://env.atlassian.net")
	t.Setenv("CLAUDIA_JIRA_PROJECT", "ENV")
	t.Setenv("CLAUDIA_CODE_ROOT", "/env")
	t.Setenv("CLAUDIA_PREFER", "Corp")
	t.Setenv("CLAUDIA_JIRA_KEYS", "A,B")
	c := Get()
	if c.GitLabHost != "env.io" || c.AtlassianURL != "https://env.atlassian.net" || c.JiraProject != "ENV" || c.CodeRoot != "/env" || c.WorkDir != "Corp" {
		t.Errorf("got %+v", c)
	}
	if len(c.TicketKeys) != 2 || c.TicketKeys[1] != "B" {
		t.Errorf("keys %v", c.TicketKeys)
	}
}

func TestBriefEvery(t *testing.T) {
	for raw, want := range map[string]time.Duration{
		"off":   0,
		"0":     0,
		"45m":   45 * time.Minute,
		"-1h":   2 * time.Hour,
		"daily": 2 * time.Hour,
	} {
		fresh(t, `{"brief_every": "`+raw+`"}`)
		if got := Get().BriefEvery; got != want {
			t.Errorf("%q: got %v want %v", raw, got, want)
		}
	}
}

func TestWorkers(t *testing.T) {
	for raw, want := range map[string]string{
		"":         "hidden",
		"hidden":   "hidden",
		" Top ":    "top",
		"bottom":   "bottom",
		"sideways": "hidden",
	} {
		fresh(t, `{"workers": "`+raw+`"}`)
		if got := Get().Workers(); got != want {
			t.Errorf("%q: got %s want %s", raw, got, want)
		}
	}
	fresh(t, `{"workers": "top"}`)
	t.Setenv("CLAUDIA_WORKERS", "bottom")
	if got := Get().Workers(); got != "bottom" {
		t.Errorf("env: %s", got)
	}
}

func TestGetIsCached(t *testing.T) {
	fresh(t, `{"jira_project": "ONE"}`)
	_ = Get()
	if err := os.WriteFile(Path(), []byte(`{"jira_project": "TWO"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := Get().JiraProject; got != "ONE" {
		t.Errorf("got %q", got)
	}
}

func TestBrokenFileKeepsDefaults(t *testing.T) {
	fresh(t, `{not json`)
	if c := Get(); c.GitLabHost != "gitlab.com" || c.WorkDir != "Work" {
		t.Errorf("got %+v", c)
	}
}

func TestMail(t *testing.T) {
	fresh(t, `{"teams": {"tenant": "t"}}`)
	if Get().Teams.Mail != nil {
		t.Error("mail stays off until configured")
	}
	for file, want := range map[string]bool{
		`{"teams": {"mail": {}}}`:                true,
		`{"teams": {"mail": {"direct": true}}}`:  true,
		`{"teams": {"mail": {"direct": false}}}`: false,
	} {
		fresh(t, file)
		if m := Get().Teams.Mail; m == nil || m.Direct() != want {
			t.Errorf("%s: direct %v, want %v", file, m, want)
		}
	}
	fresh(t, `{"teams": {"mail": {"rules": [{"from": "boss@"}, {"subject": "Approval"}]}}}`)
	if r := Get().Teams.Mail.Rules; len(r) != 2 || r[0] != (MailRule{From: "boss@"}) || r[1] != (MailRule{Subject: "Approval"}) {
		t.Errorf("rules %+v", r)
	}
}

func TestStandupDefaults(t *testing.T) {
	var s Standup
	if h, m := s.At(); h != 9 || m != 30 || s.MeetingWord() != "standup" || s.Lang() != "English" {
		t.Error("defaults")
	}
	s = Standup{Meeting: " Daily ", Time: "10:15", Language: "Czech"}
	if h, m := s.At(); h != 10 || m != 15 || s.MeetingWord() != "daily" || s.Lang() != "Czech" {
		t.Error("set")
	}
	if h, _ := (Standup{Time: "soon"}).At(); h != 9 {
		t.Error("a bad time")
	}
}

func TestReload(t *testing.T) {
	fresh(t, `{"jira_project": "ABC"}`)
	write := func(s string) {
		t.Helper()
		if err := os.WriteFile(Path(), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name, file string
		changed    bool
		err        string
		project    string
	}{
		{"untouched", `{"jira_project": "ABC"}`, false, "", "ABC"},
		{"changed", `{"jira_project": "XYZ"}`, true, "", "XYZ"},
		{"only spaces", `{ "jira_project": "XYZ" }`, false, "", "XYZ"},
		{"half written", ``, false, "", "XYZ"},
		{"not JSON", `{"jira_project": "NEW"`, false, "unexpected end", "XYZ"},
		{"not JSON, told already", `{"jira_project": "NEW"`, false, "", "XYZ"},
		{"an unknown tab", `{"jira_project": "NEW", "tabs": ["Bored"]}`, false, `"Bored"`, "XYZ"},
		{"fixed", `{"jira_project": "NEW", "tabs": ["Inbox"]}`, true, "", "NEW"},
	} {
		write(c.file)
		changed, err := Reload()
		if changed != c.changed || (err == nil) != (c.err == "") || (err != nil && !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s: changed %v, %v", c.name, changed, err)
		}
		if got := Get(); got.JiraProject != c.project || got.TicketKeys[0] != c.project {
			t.Errorf("%s: project %q keys %v", c.name, got.JiraProject, got.TicketKeys)
		}
	}
	os.Remove(Path())
	if changed, err := Reload(); changed || err != nil || Get().JiraProject != "NEW" {
		t.Errorf("a missing file keeps the config: %v %v", changed, err)
	}
}

func TestReloadTellsOfABrokenStart(t *testing.T) {
	fresh(t, `{"workers": "left"}`)
	Get()
	if _, err := Reload(); err == nil {
		t.Error("a file broken from the start is never mentioned")
	}
	if _, err := Reload(); err != nil {
		t.Error("told twice")
	}
}
