package ui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/MartyJRE/claudia/internal/claude"
	"github.com/MartyJRE/claudia/internal/gitlab"
	"github.com/MartyJRE/claudia/internal/launch"
	"github.com/MartyJRE/claudia/internal/repos"
)

// What `c` does depends on what's waiting: a review request gets reviewed, a
// mention gets explained, review threads get addressed, and a ticket gets
// whatever its state calls for.

const noWrites = "Don't change any files and don't write anything to Jira."

const checkCode = "check the code where it helps (if this folder holds many repos, find the relevant one in it)."

const explainFirst = "I haven't read it yet, so don't draft a reply. Tell me briefly what it's about, what is asked of me (if anything), " +
	"and whether we need to do something: reply, change code, decide something, or nothing. Say what you'd suggest, then wait for me. " +
	"Don't change any files or post anything until I ask."

func briefRef(key, path string, err error) string {
	if err != nil {
		return fmt.Sprintf("Read the Jira issue %s with the Atlassian MCP, including its comments", key)
	}
	return fmt.Sprintf("Read the Jira issue %s exported to %s (it includes the comments; open the images it references)", key, path)
}

// intent is one kind of session claudia can start on a ticket.
type intent struct {
	id, label string
	start     func(m *Model) (tea.Model, tea.Cmd)
	hint      string
}

// claudeForTicket offers the sessions that fit the ticket, with the cursor on
// the one its state calls for, so enter does what fits.
func (m *Model) claudeForTicket(key, summary string) (tea.Model, tea.Cmd) {
	is, known := m.ix.Issues[key]
	status := strings.ToLower(is.Status)
	var review, threads *gitlab.MR
	for _, mr := range m.gl.Review {
		if mrTicket(mr) == key && review == nil {
			review = &mr
		}
	}
	for _, mr := range m.gl.Mine {
		if mrTicket(mr) != key {
			continue
		}
		if mr.OpenThreads() > 0 && threads == nil {
			threads = &mr
		}
		if review == nil {
			review = &mr
		}
	}

	intents := []intent{
		{id: "analysis", label: "Analysis", start: func(m *Model) (tea.Model, tea.Cmd) {
			return m.ticketSession(key, summary, "analysis", "analyse", "analyse "+key+" in", nil, func(path string, err error) string {
				return fillBrief(getConfig().AnalysisPrompt, key, path, err)
			})
		}},
		{id: "implementation", label: "Implementation", start: func(m *Model) (tea.Model, tea.Cmd) {
			return m.ticketSession(key, summary, "implementation", "implement", "implement "+key+" in", nil, func(path string, err error) string {
				return fillBrief(getConfig().ImplementationPrompt, key, path, err)
			})
		}},
		{id: "general", label: "General", start: func(m *Model) (tea.Model, tea.Cmd) { return m.briefSession(key, summary) }},
		{id: "continue", label: "Continue", start: func(m *Model) (tea.Model, tea.Cmd) {
			return m.ticketSession(key, summary, "continue", "continue", "continue "+key+" in", nil, func(path string, err error) string {
				return briefRef(key, path, err) + ". I'm working on it. Check where the work stands: the branches for " + key +
					" in this repo and its MRs" + m.mrList(key) + ", against the acceptance criteria. Summarise what's done, what's left, and propose the next steps. Don't change files yet."
			})
		}},
		{id: "test", label: "Test plan", start: func(m *Model) (tea.Model, tea.Cmd) {
			return m.ticketSession(key, summary, "test", "test plan", "test plan for "+key+" in", nil, func(path string, err error) string {
				return briefRef(key, path, err) + " and look at the changes that went in for it" + m.mrList(key) +
					". It's ready for testing: write a test plan for devel from the acceptance criteria, with concrete requests or UI steps, expected results and edge cases. " + noWrites
			})
		}},
	}
	if review != nil {
		mr := *review
		intents = append(intents, intent{id: "review", label: fmt.Sprintf("Review !%d %s", mr.IID, mr.Repo()), start: func(m *Model) (tea.Model, tea.Cmd) { return m.reviewWithClaude(mr) }})
	}
	if threads != nil {
		mr := *threads
		intents = append(intents, intent{id: "fix", label: fmt.Sprintf("Fix threads on !%d %s", mr.IID, mr.Repo()), start: func(m *Model) (tea.Model, tea.Cmd) { return m.addressThreads(mr) }})
	}

	flows, under := m.flowIntents(key, summary)
	intents = append(intents, flows...)

	ask, asking := m.askingSession(key)
	if asking {
		intents = append([]intent{{id: "answer", label: "Answer " + ask.Name(), start: func(m *Model) (tea.Model, tea.Cmd) { return m.jumpTo(ask) }}}, intents...)
	}

	fits := "general"
	pending := false
	for _, mr := range m.gl.Review {
		if mrTicket(mr) == key && !mr.Draft && !mr.ApprovedByMe(m.gl.Me.Username) {
			pending = true
		}
	}
	switch {
	case asking:
		fits = "answer"
	case under != "":
		fits = under
	case pending:
		fits = "review"
	case threads != nil:
		fits = "fix"
	case known && (is.Category == "new" || strings.Contains(status, "analysis")):
		fits = "analysis"
	case known && strings.Contains(status, "test"):
		fits = "test"
	case known && is.Category == "indeterminate" && is.Mine:
		fits = "continue"
	}

	var items []choice
	for _, it := range intents {
		hint := it.hint
		switch {
		case hint != "":
		case it.id == "answer":
			hint = "needs you"
		case it.id == fits:
			hint = "fits the ticket's state"
		}
		items = append(items, choice{label: it.label, hint: hint, search: it.label, value: it})
	}
	m.chooser = newChooser("session for "+key, items, func(m *Model, ch choice) (tea.Model, tea.Cmd) {
		return ch.value.(intent).start(m)
	})
	m.chooser.cur.pos = max(0, slices.IndexFunc(intents, func(it intent) bool { return it.id == fits }))
	return m, nil
}

func fillBrief(prompt, key, path string, err error) string {
	brief := path
	if err != nil {
		brief = "Jira (use the Atlassian MCP)"
	}
	return strings.NewReplacer("{key}", key, "{brief}", brief).Replace(prompt)
}

// askingSession is the ticket's session that waits on you, so going back to it
// beats starting another.
func (m *Model) askingSession(key string) (row, bool) {
	return m.askingAmong(m.ix.TicketSess[key])
}

func (m *Model) askingAmong(ids []string) (row, bool) {
	for _, r := range m.sessions {
		if r.needsYou() && slices.Contains(ids, r.ID) {
			return r, true
		}
	}
	return row{}, false
}

// briefSession is the plain "what is this ticket about" session.
func (m *Model) briefSession(key, summary string) (tea.Model, tea.Cmd) {
	return m.ticketSession(key, summary, "general", "about", key+" in", nil, func(path string, err error) string {
		return briefRef(key, path, err) + ". Then look into this repo and summarise: what needs to be done, where in the code, and what is unclear or needs a decision. " + noWrites
	})
}

func (m *Model) mrList(key string) string {
	var urls []string
	for _, mr := range m.ix.TicketMRs[key] {
		urls = append(urls, mr.WebURL)
	}
	if len(urls) == 0 {
		return ""
	}
	return " (" + strings.Join(urls, ", ") + ")"
}

// lookAtMention explains a Jira or Confluence mention and what it needs.
func (m *Model) lookAtMention(x mention) (tea.Model, tea.Cmd) {
	pin := m.codeRootPin()
	if !x.jira {
		prompt := fmt.Sprintf("I was mentioned on the Confluence page %q (%s). Read it with the Atlassian MCP, find where I'm mentioned, and %s\n\n%s\n\n"+
			"If I then ask for a reply, show me the draft; don't post it to Confluence.", x.title, x.url, checkCode, explainFirst)
		m.pickDir("look into "+x.title+" in", "", pin, nil, func(m *Model, dir string, p claude.Profile) (tea.Model, tea.Cmd) {
			sp, _ := launch.New(dir, p, "mention: "+x.title, prompt)
			sp.Kind = "reply"
			return m.start(sp)
		})
		return m, nil
	}
	quote := "> " + strings.ReplaceAll(x.text, "\n", "\n> ")
	return m.ticketSession(x.where, x.title, "reply", "from "+firstName(x.author), "look into "+x.author+"'s mention in", pin, func(path string, err error) string {
		return fmt.Sprintf("%s mentioned me on %s (%s):\n\n%s\n\n%s, and %s\n\n%s\n\n"+
			"If I then ask for a reply, answer each of their points, briefly, in the language they wrote in, and show me the draft; don't post it to Jira.",
			x.author, x.where, x.url, quote, briefRef(x.where, path, err), checkCode, explainFirst)
	})
}

// pickTicketRepo picks a repo, those on the ticket's branch or holding its MRs
// first after pin.
func (m *Model) pickTicketRepo(key, title string, pin *pinnedDir, then func(*Model, string, claude.Profile) (tea.Model, tea.Cmd)) {
	lower := strings.ToLower(key)
	onBranch := slices.ContainsFunc(m.repos, func(r repos.Repo) bool { return strings.Contains(strings.ToLower(r.Branch), lower) })
	mrRepo := map[string]string{}
	var names []string
	for _, mr := range m.ix.TicketMRs[key] {
		if _, ok := mrRepo[mr.Project()]; !ok {
			mrRepo[mr.Project()] = fmt.Sprintf("!%d", mr.IID)
			names = append(names, mr.Repo())
		}
	}
	query := ""
	if pin == nil && !onBranch && len(names) == 1 {
		query = names[0]
	}
	m.pickDir(title, query, pin, func(r repos.Repo) (bool, string) {
		if strings.Contains(strings.ToLower(r.Branch), lower) {
			return true, "on " + r.Branch
		}
		if iid, ok := mrRepo[r.Project]; ok {
			return true, iid + " · " + r.Branch
		}
		return false, ""
	}, then)
}

// ticketSession picks a repo and starts claude paired with the ticket. prompt
// receives the exported brief; the export runs off the UI thread.
func (m *Model) ticketSession(key, summary, intent, verb, title string, pin *pinnedDir, prompt func(path string, err error) string) (tea.Model, tea.Cmd) {
	m.pickTicketRepo(key, title, pin, func(m *Model, dir string, p claude.Profile) (tea.Model, tea.Cmd) {
		name := m.sessionTitle(intent, verb, key, summary)
		atl, bg := m.atl, m.background
		return m, func() tea.Msg {
			path, err := "", error(nil)
			if atl != nil {
				path, err = exportJiraBrief(atl, key, briefDir())
			} else {
				err = m.atlErr
			}
			sp, id := launch.New(dir, p, name, prompt(path, err))
			sp.Kind = intent
			_ = m.links.SetTicket(id, key)
			return startMsg{sp, bg}
		}
	})
	return m, nil
}

// reviewWithClaude runs the review-mr skill on the MR together with the related
// MRs of the same change.
func (m *Model) reviewWithClaude(mr gitlab.MR) (tea.Model, tea.Cmd) {
	rel := related(mr, m.gl)
	var urls []string
	for _, o := range rel {
		urls = append(urls, o.WebURL)
	}
	m.seen.mark(rel...)
	name := m.sessionTitle("review", "review", mrTicket(mr), mr.Title)
	prompt := strings.ReplaceAll(getConfig().ReviewPrompt, "{urls}", strings.Join(urls, " ")) + m.teamsReplyNote(urls)
	return m.inClone(mr, "review", name, prompt, urls)
}

// addressThreads works through the open review remarks on one of my MRs.
func (m *Model) addressThreads(mr gitlab.MR) (tea.Model, tea.Cmd) {
	m.seen.mark(mr)
	prompt := fmt.Sprintf("Address the unresolved review threads on my MR %s (branch %s). If this clone isn't on %s, check it out first, and stop and ask if the working tree has changes. "+
		"Read the threads with `glab api projects/%d/merge_requests/%d/discussions`. For each one, decide whether the remark is right: if it is, fix it on this branch; if not, draft a reply explaining why. "+
		"Then summarise the changes and the replies you propose. Don't push, post replies or resolve threads until I confirm.",
		mr.WebURL, mr.SourceBranch, mr.SourceBranch, mr.ProjectID, mr.IID)
	return m.inClone(mr, "fix", m.sessionTitle("fix", "fix threads", mrTicket(mr), mr.Title), prompt, []string{mr.WebURL})
}

// inClone starts claude in a local clone of the MR's project, asking which one
// when there are several and falling back to the repo picker when there is none.
func (m *Model) inClone(mr gitlab.MR, verb, name, prompt string, urls []string) (tea.Model, tea.Cmd) {
	launchIn := func(m *Model, dir string) (tea.Model, tea.Cmd) {
		sp, id := launch.New(dir, launch.ProfileFor(dir, m.store.Profiles), name, prompt)
		sp.Kind = verb
		if err := m.links.AddMRs(id, urls); err != nil {
			m.setFlash(err.Error(), true)
		}
		if t := mrTicket(mr); t != "" {
			_ = m.links.SetTicket(id, t)
		}
		return m.start(sp)
	}
	clones := repos.Clones(m.repos, mr.Project(), mr.SourceBranch)
	switch len(clones) {
	case 0:
		m.setFlash("no local clone of "+mr.Project()+" — pick where to run it", false)
		m.pickRepo(verb+" "+mr.Repo()+" in", mr.Repo(), nil, func(m *Model, dir string, _ claude.Profile) (tea.Model, tea.Cmd) {
			return launchIn(m, dir)
		})
		return m, nil
	case 1:
		return launchIn(m, clones[0].Dir)
	}
	var items []choice
	for _, c := range clones {
		items = append(items, pathChoice(c.Dir, repos.Root(), c.Branch, c.Dir))
	}
	m.chooser = newChooser(verb+" in clone", items, func(m *Model, ch choice) (tea.Model, tea.Cmd) {
		return launchIn(m, ch.value.(string))
	})
	return m, nil
}

// claudeForInbox: the session each kind of waiting item needs.
func (m *Model) claudeForInbox(it inboxItem) (tea.Model, tea.Cmd) {
	m.forItem = it.key()
	switch it.kind {
	case kReview:
		return m.reviewWithClaude(it.mr)
	case kThreads:
		return m.addressThreads(it.mr)
	case kMention, kPage:
		return m.lookAtMention(it.ment)
	case kClaude:
		return m.jumpTo(it.sess)
	case kTeams:
		return m.lookAtTeams(it.tw)
	case kInvite:
		m.answerInvite(it.tw)
	case kMail:
		return m.lookAtMail(it.tw)
	case kFlow:
		m.forItem = ""
		return m.claudeForFlow(it)
	case kReport:
		if r, ok := m.openReport(it); ok {
			return m.jumpTo(r)
		}
	}
	return m, nil
}

var commitPrefix = regexp.MustCompile(`^(?i)(draft:\s*)?([a-z]+(\([^)]*\))?!?:\s*)?`)

// sessionTitle names a session after what it's about rather than its ticket
// key: "review: Expose gender on suggestions". The ticket's summary wins; else
// the MR title without its "feat(KEY):" prefix. session_names in the config
// overrides the shape per intent.
func (m *Model) sessionTitle(intent, verb, key, fallback string) string {
	about := commitPrefix.ReplaceAllString(strings.TrimSpace(fallback), "")
	if is, ok := m.ix.Issues[key]; ok && is.Summary != "" {
		about = is.Summary
	}
	if about == "" {
		about = key
	}
	if r := []rune(about); len(r) > 50 {
		about = strings.TrimSpace(string(r[:49])) + "…"
	}
	if tpl := getConfig().SessionNames[intent]; tpl != "" {
		name := strings.NewReplacer("{key}", key, "{summary}", about, "{verb}", verb).Replace(tpl)
		if name = strings.Trim(name, " -:_"); name != "" {
			return name
		}
	}
	return verb + ": " + about
}

func firstName(s string) string {
	s, _, _ = strings.Cut(s, " ")
	s, _, _ = strings.Cut(s, ".")
	return s
}
