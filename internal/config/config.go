// Package config holds the site-specific settings: where GitLab and Atlassian
// live and which Jira project to follow. They come from
// ~/.config/claudia/config.json, and environment variables override the file.
package config

import (
	"bytes"
	"cmp"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"
)

type Config struct {
	// GitLabHost defaults to glab's configured host.
	GitLabHost string `json:"gitlab_host"`
	// AtlassianURL is the Jira/Confluence site, e.g. https://example.atlassian.net.
	AtlassianURL string `json:"atlassian_url"`
	// JiraProject is the project whose sprint the team view shows.
	JiraProject string `json:"jira_project"`
	// TicketKeys are the project keys recognised in branches and titles;
	// defaults to JiraProject.
	TicketKeys []string `json:"ticket_keys"`
	// CodeRoot is where git repos are discovered; defaults to ~/Documents/Code.
	CodeRoot string `json:"code_root"`
	// WorkDir is the folder under CodeRoot whose repos are listed first and
	// started with the work profile; defaults to "Work".
	WorkDir string `json:"work_dir"`
	// AssistantDir is where the pickers of the @ assistant and of a mention
	// without a known repo start; defaults to CodeRoot.
	AssistantDir string `json:"assistant_dir"`
	// PersonalDir is the folder under CodeRoot where new GitHub repos go;
	// defaults to "Personal".
	PersonalDir string `json:"personal_dir"`
	// Profiles names Claude Code config dirs, e.g. {"work": "~/.claude-work"}.
	// Without it every ~/.claude and ~/.claude-<name> dir is used, named
	// "default" and <name>.
	Profiles map[string]string `json:"profiles"`
	// WorkProfile is the profile for repos under WorkDir; defaults to "work"
	// when such a profile exists.
	WorkProfile string `json:"work_profile"`
	// Vault is an Obsidian vault whose notes are shown next to tickets.
	Vault string `json:"vault"`
	// VaultProjects is the vault folder holding one subfolder per ticket;
	// defaults to "01 - Projects".
	VaultProjects string `json:"vault_projects"`
	// BriefEvery is how often the inbox brief is rewritten, e.g. "2h"; "off"
	// leaves only the on-demand refresh. Defaults to 2h.
	BriefEveryRaw string        `json:"brief_every"`
	BriefEvery    time.Duration `json:"-"`
	// RemoteControl lists the profiles whose sessions start with Remote Control,
	// e.g. ["work"].
	RemoteControl []string `json:"remote_control"`
	// ReviewPrompt starts a review session; {urls} is replaced by the MR links,
	// e.g. "/review-mr {urls}" to use a review skill.
	ReviewPrompt string `json:"review_prompt"`
	// AnalysisPrompt starts the analysis of a ticket that isn't started yet;
	// {key} is the ticket key and {brief} where its exported description is.
	AnalysisPrompt string `json:"analysis_prompt"`
	// ImplementationPrompt starts implementing a ticket; same placeholders.
	ImplementationPrompt string `json:"implementation_prompt"`
	// SessionNames names sessions per intent (analysis, implementation,
	// general, review, fix, test, continue, reply), e.g. {"analysis":
	// "{key}-analysis"}; {key}, {summary} and {verb} are filled in.
	SessionNames map[string]string `json:"session_names"`
	// Keys rebinds actions, e.g. {"sessions.close": "ctrl+w"}; a list binds
	// several keys. `claudia keys` lists the actions.
	Keys map[string]KeyList `json:"keys"`
	// RoundedPillsRaw: false draws pills square, for fonts without the Nerd
	// Font half circles. Ghostty ships them, so they're on by default.
	RoundedPillsRaw *bool `json:"rounded_pills"`
	// TerminalRaw pins the terminal app claudia runs in, e.g. "iTerm2";
	// "auto" or empty detects it.
	TerminalRaw string `json:"terminal"`
	// AnimationsRaw: false keeps status glyphs and spinners still.
	AnimationsRaw *bool `json:"animations"`
	// WorkersRaw places claudia's own headless claude runs (brief, summaries)
	// in the Sessions tab: "hidden" (the default), "top" or "bottom".
	WorkersRaw string `json:"workers"`
	// Tabs are the tabs shown, in order, by name; empty shows all but the Board.
	Tabs []string `json:"tabs"`
	// Teams links review requests posted in a Teams channel to their MRs.
	Teams   Teams   `json:"teams"`
	Board   Board   `json:"board"`
	Standup Standup `json:"standup"`
}

type Board struct {
	// Statuses puts the tickets in a Jira status into a Board column by name,
	// e.g. {"Ready for QA": "QA"}, over the column claudia would work out.
	Statuses map[string]string `json:"statuses"`
}

type Standup struct {
	// Meeting is a word in the title of your standup in the calendar.
	Meeting string `json:"meeting"`
	// Time is when standup is, "09:30", for when the calendar can't tell.
	Time string `json:"time"`
	// Language the talking points are written in.
	Language string `json:"language"`
}

func (s Standup) MeetingWord() string {
	return strings.ToLower(cmp.Or(strings.TrimSpace(s.Meeting), "standup"))
}

func (s Standup) Lang() string { return cmp.Or(strings.TrimSpace(s.Language), "English") }

// At is standup's hour and minute, 09:30 unless set.
func (s Standup) At() (int, int) {
	if t, err := time.Parse("15:04", strings.TrimSpace(s.Time)); err == nil {
		return t.Hour(), t.Minute()
	}
	return 9, 30
}

type Teams struct {
	// Tenant and ClientID name the Entra app claudia signs in with (device
	// code, delegated ChannelMessage.Read.All and ChannelMessage.Send).
	Tenant   string `json:"tenant"`
	ClientID string `json:"client_id"`
	// TeamID and ChannelID are the channel review requests are posted in;
	// both are in the channel's "Get link to channel" URL.
	TeamID    string `json:"team_id"`
	ChannelID string `json:"channel_id"`
	// Me is your Teams display name, to tell your replies from others'.
	Me string `json:"me"`
	// Mail lists unread Outlook mail in the Inbox, once the app has Mail.Read.
	Mail *Mail `json:"mail,omitempty"`
}

type Mail struct {
	// DirectRaw: mail with you in To that Outlook files as Focused; default on.
	DirectRaw *bool `json:"direct,omitempty"`
	// Rules list mail regardless of recipients, e.g. {"from": "boss@"}.
	Rules []MailRule `json:"rules,omitempty"`
}

func (m Mail) Direct() bool { return m.DirectRaw == nil || *m.DirectRaw }

// MailRule matches when every field it sets is a case-insensitive substring:
// From of the sender's address or name, Subject of the subject.
type MailRule struct {
	From    string `json:"from,omitempty"`
	Subject string `json:"subject,omitempty"`
}

func (c Config) RoundedPills() bool { return c.RoundedPillsRaw == nil || *c.RoundedPillsRaw }

func (c Config) Animations() bool { return c.AnimationsRaw == nil || *c.AnimationsRaw }

// Terminal is the pinned terminal app, or "" to detect it.
func (c Config) Terminal() string {
	if v := strings.TrimSpace(c.TerminalRaw); !strings.EqualFold(v, "auto") {
		return v
	}
	return ""
}

var WorkerPlaces = []string{"hidden", "top", "bottom"}

// Workers is where the Sessions tab lists claudia's workers; anything but
// top or bottom hides them.
func (c Config) Workers() string {
	if v := strings.ToLower(strings.TrimSpace(c.WorkersRaw)); v == "top" || v == "bottom" {
		return v
	}
	return "hidden"
}

// KeyList is one key or a list of them.
type KeyList []string

func (k *KeyList) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*k = KeyList{one}
		return nil
	}
	return json.Unmarshal(b, (*[]string)(k))
}

const defaultReviewPrompt = "Review these merge requests as one change: {urls}. " +
	"Read each diff and its existing discussion with glab, read the surrounding code where the diff isn't enough, " +
	"and check that the MRs fit together. List findings by severity with file and line. Don't post anything to GitLab."

const defaultImplementationPrompt = "Read the Jira issue {key} at {brief} and implement it in this repo. " +
	"Check out the ticket's branch if there is one, else create one from the base branch; stop and ask if the working tree has changes. " +
	"Plan first and show me the plan, then implement it with tests. Don't push and don't write anything to Jira until I confirm."

const defaultAnalysisPrompt = "Read the Jira issue {key} at {brief} and analyse it before implementation: " +
	"what changes where in this codebase, the rollout steps, what's out of scope, and the open questions. " +
	"Don't change any files and don't write anything to Jira."

var (
	mu     sync.Mutex
	loaded bool
	cfg    Config
	// seen is the file as Reload last judged it, good or bad.
	seen []byte
)

func Path() string {
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "claudia", "config.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "claudia", "config.json")
}

// Get is the config as last read; Reload takes in a changed file.
func Get() Config {
	mu.Lock()
	defer mu.Unlock()
	if !loaded {
		b, _ := os.ReadFile(Path())
		cfg, loaded = parse(b), true
		if check(b) == nil {
			seen = b
		}
	}
	return cfg
}

// Reload reads the file again and says whether the config changed. A file that
// doesn't check out keeps the config as it was, and its error is told once. A
// missing or empty one is taken for a write under way.
func Reload() (bool, error) {
	Get()
	b, err := os.ReadFile(Path())
	if err != nil || len(bytes.TrimSpace(b)) == 0 {
		return false, nil
	}
	mu.Lock()
	defer mu.Unlock()
	if bytes.Equal(b, seen) {
		return false, nil
	}
	seen = b
	if err := check(b); err != nil {
		return false, err
	}
	c := parse(b)
	if reflect.DeepEqual(c, cfg) {
		return false, nil
	}
	cfg = c
	return true, nil
}

func check(b []byte) error {
	f, err := decode(b)
	if err != nil {
		return err
	}
	return Check(f)
}

// parse reads the file's contents and fills in the environment and defaults.
func parse(b []byte) Config {
	var cfg Config
	_ = json.Unmarshal(b, &cfg)
	env := func(dst *string, key string) {
		if v := os.Getenv(key); v != "" {
			*dst = v
		}
	}
	env(&cfg.GitLabHost, "CLAUDIA_GITLAB_HOST")
	env(&cfg.AtlassianURL, "ATLASSIAN_BASE_URL")
	env(&cfg.JiraProject, "CLAUDIA_JIRA_PROJECT")
	env(&cfg.CodeRoot, "CLAUDIA_CODE_ROOT")
	env(&cfg.WorkDir, "CLAUDIA_PREFER")
	env(&cfg.WorkersRaw, "CLAUDIA_WORKERS")
	if k := os.Getenv("CLAUDIA_JIRA_KEYS"); k != "" {
		cfg.TicketKeys = strings.Split(k, ",")
	}

	if cfg.GitLabHost == "" {
		if out, err := exec.Command("glab", "config", "get", "host").Output(); err == nil {
			cfg.GitLabHost = strings.TrimSpace(string(out))
		}
	}
	if cfg.GitLabHost == "" {
		cfg.GitLabHost = "gitlab.com"
	}
	cfg.AtlassianURL = strings.TrimSuffix(cfg.AtlassianURL, "/")
	if len(cfg.TicketKeys) == 0 && cfg.JiraProject != "" {
		cfg.TicketKeys = []string{cfg.JiraProject}
	}
	home, _ := os.UserHomeDir()
	for name, dir := range cfg.Profiles {
		if strings.HasPrefix(dir, "~/") {
			cfg.Profiles[name] = filepath.Join(home, dir[2:])
		}
	}
	if strings.HasPrefix(cfg.Vault, "~/") {
		cfg.Vault = filepath.Join(home, cfg.Vault[2:])
	}
	if cfg.VaultProjects == "" {
		cfg.VaultProjects = "01 - Projects"
	}
	cfg.BriefEvery = 2 * time.Hour
	if v := cfg.BriefEveryRaw; v == "off" || v == "0" {
		cfg.BriefEvery = 0
	} else if d, err := time.ParseDuration(v); err == nil && d > 0 {
		cfg.BriefEvery = d
	}
	if cfg.WorkProfile == "" {
		cfg.WorkProfile = "work"
	}
	if cfg.CodeRoot == "" {
		cfg.CodeRoot = filepath.Join(home, "Documents", "Code")
	} else if strings.HasPrefix(cfg.CodeRoot, "~/") {
		cfg.CodeRoot = filepath.Join(home, cfg.CodeRoot[2:])
	}
	if cfg.AssistantDir == "" {
		cfg.AssistantDir = cfg.CodeRoot
	} else if strings.HasPrefix(cfg.AssistantDir, "~/") {
		cfg.AssistantDir = filepath.Join(home, cfg.AssistantDir[2:])
	}
	if cfg.WorkDir == "" {
		cfg.WorkDir = "Work"
	}
	if cfg.PersonalDir == "" {
		cfg.PersonalDir = "Personal"
	}
	if cfg.ReviewPrompt == "" {
		cfg.ReviewPrompt = defaultReviewPrompt
	}
	if cfg.AnalysisPrompt == "" {
		cfg.AnalysisPrompt = defaultAnalysisPrompt
	}
	if cfg.ImplementationPrompt == "" {
		cfg.ImplementationPrompt = defaultImplementationPrompt
	}
	return cfg
}
