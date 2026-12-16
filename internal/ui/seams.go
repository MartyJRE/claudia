package ui

import (
	"os"
	"os/exec"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/MartyJRE/claudia/internal/atlassian"
	"github.com/MartyJRE/claudia/internal/claude"
	"github.com/MartyJRE/claudia/internal/config"
	"github.com/MartyJRE/claudia/internal/flow"
	"github.com/MartyJRE/claudia/internal/gitlab"
	"github.com/MartyJRE/claudia/internal/launch"
	"github.com/MartyJRE/claudia/internal/repos"
	"github.com/MartyJRE/claudia/internal/teams"
	"github.com/MartyJRE/claudia/internal/tmux"
	"github.com/MartyJRE/claudia/internal/update"
	"github.com/MartyJRE/claudia/internal/watch"
)

// Everything that leaves the process goes through these, so tests can stand in for it.
var (
	getConfig    = config.Get
	reloadConfig = config.Reload

	startSession    = launch.Start
	switchClient    = tmux.Switch
	tmuxRunning     = tmux.Running
	hasTmuxSession  = tmux.HasSession
	joinSplit       = tmux.JoinSplit
	unsplitWindow   = tmux.Unsplit
	newLocator      = tmux.NewLocator
	processSessions = claude.ProcessSessions
	locatePane      = (*tmux.Locator).Pane
	locateHost      = (*tmux.Locator).Host
	listSessions    = (*claude.Store).Sessions
	scanUsage       = (*claude.UsageScanner).Scan
	killProcess     = syscall.Kill

	cmdOutput         = (*exec.Cmd).Output
	cmdCombinedOutput = (*exec.Cmd).CombinedOutput
	cmdRun            = (*exec.Cmd).Run
	execProcess       = tea.ExecProcess
	executable        = os.Executable
	tickAfter         = tea.Tick
	clockNow          = time.Now

	fetchGitlab = gitlab.Fetch
	fetchMR     = gitlab.FetchMR
	approveMR   = gitlab.Approve
	unapproveMR = gitlab.Unapprove
	rebaseMR    = gitlab.Rebase
	findRepos   = repos.Find
	createRepo  = repos.Create

	fetchJira       = (*atlassian.Client).FetchJira
	fetchTickets    = (*atlassian.Client).Issues
	addFlows        = (*atlassian.Client).AddFlows
	fetchConfluence = (*atlassian.Client).FetchConfluence
	exportJiraBrief = (*atlassian.Client).ExportBrief
	jiraTransitions = (*atlassian.Client).Transitions
	transitionIssue = (*atlassian.Client).Transition

	openFlows = flow.Open

	newTeams     = teams.New
	fetchTeams   = (*teams.Client).Fetch
	respondTeams = (*teams.Client).Respond

	updateAvailable = update.Available
	fetchUpdate     = update.Fetch
	installUpdate   = update.Install
	fetchReleases   = update.Releases
	currentVersion  = update.Current
	stopWatcher     = watch.Stop
	spawnWatcher    = watch.Spawn
)
