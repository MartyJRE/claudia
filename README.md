<p align="center">
  <img src="assets/logo.png" width="128" alt="claudia logo">
</p>

<h1 align="center">claudia</h1>

<p align="center">
  <b>A terminal cockpit for Claude Code.</b><br>
  Who's waiting on you, your merge requests, your sprint and every Claude session, in one TUI.
</p>

<p align="center">
  <a href="https://github.com/MartyJRE/claudia/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/MartyJRE/claudia/ci.yml?branch=main&style=flat-square&label=CI" alt="CI"></a>
  <img src="https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2FMartyJRE%2Fclaudia%2Fbadges%2Fcoverage.json&style=flat-square" alt="coverage">
  <img src="https://img.shields.io/endpoint?url=https%3A%2F%2Fraw.githubusercontent.com%2FMartyJRE%2Fclaudia%2Fbadges%2Fswift-coverage.json&style=flat-square" alt="swift coverage">
  <img src="https://img.shields.io/badge/go-1.24+-61afef?style=flat-square&logo=go&logoColor=white" alt="Go 1.24+">
  <img src="https://img.shields.io/badge/macOS-tmux-c678dd?style=flat-square&logo=apple&logoColor=white" alt="macOS + tmux">
  <img src="https://img.shields.io/badge/GitLab%20·%20Jira%20·%20Confluence-98c379?style=flat-square" alt="GitLab, Jira, Confluence">
</p>

<p align="center">
  <img src="assets/inbox.svg" width="860" alt="claudia's Inbox: everyone waiting on you, oldest first">
</p>

claudia lists review requests, Jira and Confluence mentions, Teams messages,
review threads on your MRs and Claude sessions that need input, oldest first, and jumps you into the
right Claude Code session for each: a review, what a mention is about, the fixes.

Claude itself always runs as the real `claude` CLI in tmux windows, so nothing
of Claude Code is reimplemented or lost. claudia only finds, starts, resumes and
switches between those sessions.

## Views

| Key | View | What it shows |
|---|---|---|
| 1 | Inbox | Everyone waiting on you, oldest first |
| 2 | Sessions | Live and recent Claude sessions with status, branch, ticket, model, and a line on where each stands |
| 3 | Review | MRs where you are a reviewer and haven't approved yet |
| 4 | My MRs | Your open MRs (reviewers, pipelines, review threads) and recently merged ones |
| 5 | Jira | Your sprint, or the team's |
| 6 | Mentions | Jira comments and Confluence pages that mention you |
| 7 | Confluence | Pages you edited recently |
| 8 | Notes | Your Obsidian vault as a folder tree, or recently edited first |
| 9 | Usage | Tokens and API-equivalent cost per day or per ticket, plan limits |
| `tab` | Standup | What you did since the last standup, what's on today, what's blocked |
| | Board | Your tickets and reviews as a kanban by stage; off unless `tabs` lists it, see [Board](#board) |
| | Flows | Every ticket's way through its workflow; there once you have one, see [Workflows](#workflows) |

Every view lists its keys in the footer, and every key can be rebound (see
`keys` under [Configuration](#configuration)).

## Sessions

<img src="assets/sessions.svg" width="860" alt="Sessions grouped by repo, with recently closed ones below">

Sessions are grouped by repo, each with its `/color` dot. Under each one, a
line says where it stands ("OK to merge?", "Waiting: Michal to approve",
"PR #5 open"). The watcher writes it on Haiku when the session stops, from the
last few turns, in a separate headless run that leaves the session itself
alone. When it says Claude is asking you something, the session shows
`◆ needs you` and joins the Inbox, as if it were waiting on a prompt; when it
says the work is done, `✓ done`, so finished sessions stand out to close.

While Claude works, the status says what at, from its newest tool call:
`running` a command, `editing` or `reading` a file, `delegating` to agents,
`thinking` between calls (`reviewing` in a review session), each with its own
small looping glyph, and the command or file follows the session's name.

The live ones stay in the order they started, so activity never reshuffles the
list. A group holding a single session is just that session's row, with the
group named on it. Below them, **Recently closed** keeps the last few closed
sessions a keypress from coming back.

| Key | In Sessions |
|---|---|
| `enter` | jump to the session, or resume a closed one |
| `R` | resume a closed session |
| `K` | kill a session; the transcript stays, so `R` brings it back |
| `m` / `S` / `U` | mark sessions, tile the marked ones side by side, send them back |
| `t` / `J` | set the session's ticket / go to it |
| `o` / `y` | open its MR / copy its id |
| `P` | comment inline on its plan, see [Plan comments](#plan-comments) |
| `v` / `a` / `space` | layout: by repo, by ticket or flat / show every closed one / fold a group |

`S` tiles the marked sessions (plus the one under the cursor) into one window in
a `splits` tmux session and takes you there; closing one re-tiles the rest. `U`
sends each back to a window of its own in the session it came from.

## Board

<img src="assets/board.svg" width="860" alt="Board: tickets in columns by stage, each saying whose turn it is">

The Board is off by default. Turn it on by naming it in `tabs`, e.g.
`["Inbox", "Board", "Sessions", "Review", "My MRs", "Jira"]`. It only shows where
things stand: it starts nothing and writes nothing on its own.

Your sprint's tickets sit in columns: Up next, Plan, Building, Review, Merge, QA,
and Done with `d`. No stage is stored. Each refresh works it out, first match from
the right:

| Column | When |
|---|---|
| QA | An MR is merged and none is open |
| Merge | An MR is approved, its pipeline is green and no threads are open |
| Review | An MR is open |
| Building | A draft MR, an implementation, fix or test session, or Claude at work on the ticket's branch |
| Plan | An analysis session or a plan |

The Jira status counts too, since merged MRs drop out of GitLab's list after a few
days: a ticket goes to the further of the two. `board.statuses` pins a status to a
column.

Each card says whose turn it is. `◆ needs you` means a session asks, or the Inbox
has something for the ticket; these go first. Otherwise it's Claude at work,
`⧗ waiting` on someone else, or yours, with the next step. The last line has the
ticket's cost so far, its sessions and its MRs.

`r` cycles between Tickets, Reviews and All. Reviews are cards of their own, one
per open MR where you're a reviewer: Requested, Reviewing, Check findings, Waiting
on author, and Done once you approve. On All they join the ticket columns.

←/→ switch tabs as anywhere else until `↓` steps into the board; then they move
between columns, and `↑` on a top card (or `esc`) steps back out. `enter` goes to
the card's session, `c` starts Claude on it, `o` opens it, `m` moves the ticket in
Jira. `a` shows the team's sprint, and `f` steps through the coming sprints.

## My MRs, Jira and Usage

**My MRs**, with pipelines, approvals and what changed since you last looked:

<img src="assets/mrs.svg" width="860" alt="My MRs: open ones, then recently merged">

**Jira**, your sprint as sprint › epic › story, with what each cost so far:

<img src="assets/jira.svg" width="860" alt="Jira: the sprint as a tree of epics and stories">

**Usage**, cost per day split by model, and plan limits:

<img src="assets/usage.svg" width="860" alt="Usage: tokens and cost per day, bars split by model">

`v` switches Usage to cost per ticket, grouped under epics, with sessions on no
ticket last:

<img src="assets/epics.svg" width="860" alt="Usage by ticket: each epic's total and its stories with status and cost">

An epic's total has everything under it, subtasks and past sprints too; tickets
that left the sprint are looked up in Jira. The Jira view's COST column shows the
same epic totals, and a story's cost there includes its subtasks. Both count only
the sessions on this machine, not your teammates'.

The numbers come from a cost ledger in the state dir: every session's
tokens and cost (its subagents included) are added as transcripts are read, and
kept after Claude Code deletes old transcripts. The first scan reads every
transcript on disk. A session counts toward the ticket claudia knows it by (set
by hand, from its MR or branch), else the last ticket branch in its transcript.
claudia's own headless runs (brief, summaries) aren't counted.

## Standup

The Standup tab has your talking points: **Yesterday**, **Today** and
**Blocked**, a few bullets each, with the facts they came from below so you can
trust them. They're written once a day, the first time you open the tab, by a
cheap headless run on Haiku, and `r` rewrites them, `y` copies them.

Yesterday covers the time since the last standup: the latest meeting in your
calendar whose title has `standup.meeting` (default "standup", through
[Teams](#teams-setup)), else the previous working day at `standup.time`
(default 09:30). It takes in MRs you opened, merged and approved and the
sessions you worked in. Today is your tickets in progress and today's meetings;
Blocked is your open MRs waiting on review and your tickets in a blocked or
waiting status, and for how long. The
points are in `standup.language` (default English). `claudia standup` prints
fresh ones from a shell.

## Workflows

A workflow takes a ticket through steps, each a Claude session of its own:
analyse, implement, test plan, whatever your process is. It's a JSON file in
`~/.config/claudia/workflows/`: drop one in to plug it in, delete it to unplug
it. Without any, claudia has no trace of them.

```json
{
  "label": "Hot tub",
  "match": {"labels": ["hot-tub"]},
  "steps": [
    {"name": "analyse", "posts": "never", "prompt": "/story-analysis {key}"},
    {"name": "implement", "start": "ask", "prompt": "Implement {key}, described in {brief}"},
    {"name": "db check", "start": "auto", "when": {"labels": ["db"]}, "prompt": "Check the migrations of {key}"}
  ]
}
```

`c` on a ticket that `match` fits (by `labels`, `types` and `statuses`; every
ticket without it) offers the workflow among the other sessions. Once the ticket
is under way its next step is preselected. A step's session ends by reporting
`claudia ctl step done|ask|failed "<text>"`, which is what moves the ticket on.
Run a step again and what came after it counts as not done.

<img src="assets/flows.svg" width="860" alt="Flows: each ticket as a track through its workflow's steps, with live activity and limits below">

The **Flows** tab draws each ticket as a track through the steps, then the ones
in the workflow's `queue`. Below are what the selected ticket's session is doing
right now and the limits automatic steps keep to.

| Key | In Flows |
|---|---|
| `enter` | go to the step's session |
| `c` / `C` | start, approve, try again or answer, whichever the ticket needs |
| `space` | one ticket's steps under each other, and back |
| `o` / `M` / `J` | open the ticket in Jira / its MR / go to it in the Jira tab |
| `p` | hold automatic steps, or let them start again |
| `d` | show finished and closed tickets too |

What a step asks, its failures and the steps waiting for your OK are in the
Inbox as `flow` items: `enter` goes to the session, `c` approves the next step or
tries a failed one again. A session that stops without a report counts as asking.

| Step | |
|---|---|
| `prompt` | What the session starts with; `{key}` is the ticket, `{brief}` the file its description was exported to |
| `start` | `manual` (default): you start it with `c`. `ask`: once the step before is done, the Inbox asks for your OK. `auto`: it starts on its own then |
| `posts` | What goes to Jira, GitLab and Teams: `ask` (default) shows you the exact text first, `never` posts nothing, `auto` posts by itself |
| `when` | Like `match`; the step is skipped on tickets that don't fit |
| `permission_mode` | Claude's `--permission-mode`, yours by default |

A workflow can also set `dir` (where every step runs, else you pick a repo for
the first one and the rest follow it), `profile` (a Claude profile by name) and
`launcher`, a command that runs in `claude`'s place and gets its arguments, e.g.
`["scripts/start.sh", "bot-1"]` in `dir`.

**Automatic steps** are started by the background watcher, one at a time. They
wait while `max_running` tickets of the workflow have a step running (default 1),
while plan usage is at `max_usage` percent or more (default 80; 100 turns the
check off), and while a ticket in Jira is closed or someone else's. A question or
a failure always stops the ticket, and nothing is retried by itself. `tab` on a
ticket's steps in the `c` chooser makes every step of that ticket ask first, and
`claudia ctl flow pause` holds all automatic starts until `resume`.

`"queue": "<JQL>"` lists the tickets waiting to be taken. With a first step
that's `auto`, the workflow also takes tickets from it by itself, as long as fewer than `max_running` are
unfinished. A step that can't tell which repo it belongs in asks you.

A process that runs elsewhere, say a bot with a queue of its own, plugs in with
`"status": ["my-status"]`: a command, found next to the workflow files or on
PATH, that claudia runs every minute and that prints where each ticket stands:

```json
[{"ticket": "ABC-12", "step": "review", "state": "waiting", "ask": "Merge it?", "url": "https://…", "since": "2026-12-01T10:00:00Z"}]
```

`state` is `running`, `waiting`, `done` or `failed`; `ask`, `url` and `since` are
optional. Its questions reach the Inbox the same way, and `c` drafts your answer.
One meant for someone else names them in `who`: it shows in Flows and stays out
of your Inbox.

Posts are signed "Written by Claude, reviewed by &lt;you&gt;", or "not reviewed by a
person" when the step posts by itself. `"mark": false` leaves that out, and
`"mark": {"reviewed": "…{name}…", "unreviewed": "…"}` words it your way. `posts`
and `mark` are instructions to Claude, not a lock; for that, use
`permission_mode` or Claude's own deny rules.

## Everywhere

**`c` starts the Claude session the item calls for**: a review for a review
request, fixes for review threads, and for a mention an explanation of what it's
about and whether you need to do anything. On a ticket it asks which kind
(analysis, implementation, general, review, …), with the one that fits the
ticket's state preselected, so `enter` just goes; a session of the ticket's that
waits on you comes first. `C` does the same in the background: you stay in
claudia and get a ping when it needs you. While a session started for an Inbox
item (or on its MR) runs, the item's row leads with that session's status, so
you can see it's being handled.

**The brief.** The Inbox opens with a short brief in plain English, written by a
headless `claude -p` over claudia's own data (no tools): who's waited longest,
what's failing, what to do next. It's rewritten every `brief_every` (default
`2h`, `off` to disable) and on `R`; `claudia brief` prints a fresh one.

**The assistant.** `@` opens an assistant session that knows claudia's commands,
for "what should I do first?" and small errands. It lasts the day: `@` jumps
back to it or resumes it, and the next day asks where to start a fresh one
(`assistant_dir` is listed first). `!` closes it and starts a clean one now.

**Links and new sessions.** `u` opens any link in Claude (also
`claudia open <link>` from a shell): an MR link gets reviewed in your local
clone even if it isn't assigned to you, a Jira link gets what the ticket needs,
anything else lands in a repo you pick. `n` starts a plain session in any repo,
or in a new one: its last row, `+ new repo`, creates the folder, `git init`s it
and adds an empty remote as origin. Under `personal_dir` (default `Personal`)
the remote goes on GitHub via `gh`, private unless you pick otherwise. Next to
your clones under `work_dir` it goes in their GitLab group via `glab`, internal
unless you pick otherwise. The default branch is asked last, prefilled with
`master` on GitLab and `main` on GitHub.

**Notes.** With an Obsidian vault configured, every ticket shows its notes: the
ones in its project folder and every note that mentions the key (an epic
includes its stories' notes). `N` lists them, `enter` reads one, `e` edits it in
your editor (`$VISUAL`, else `$EDITOR`, else vi), `w` writes a new one into the
ticket's folder.

**Several at once.** `V` selects several rows, like vim's line-wise visual mode:
`j`/`k` extend it, `c` (or `C` for the background) asks what to do with them,
e.g. "close all of these", and hands the lot to one Claude session. It lists
what it will do and waits for your go-ahead before anything that can't be
undone. Works in the Inbox, Review, My MRs, Jira, Mentions and Confluence.

**Layouts.** `v` switches a view's layout, and the subtitle names the one you're
in: the Inbox by kind, Review and My MRs by repo (My MRs also by state: failed
pipeline, open threads, needs rebase, …), Mentions by ticket or space,
Confluence by space, Jira by sprint › epic, by epic or flat, Notes as folders
or recently edited. `space` folds a group, and outside Notes `-` folds all and
`+` opens all. A group with a single item is just that item's row, with the
group named beside it. Each view remembers its layout. In the Inbox and the MR
views, `t` lists an MR's review threads.

## Plan comments

When a session in plan mode shows you its plan, `P` on it (in Sessions, or on
its Inbox item) opens the plan for inline comments, instead of editing the
plan file in your editor. Only when you ask for it; plans you're happy with
you approve in Claude as usual.

`j`/`k` move, `V` selects several lines, `c` comments on the line or the
selection (`alt+enter` for a new line in the comment), `e` edits and `d`
deletes the comment under the cursor. `s` sends them all to the session's plan
prompt as "Tell Claude what to change", each under the lines it's about:

```
Comments on the plan:

> - Keep state in `migrations/state.json`
put it in the DB instead, the file is gone after a redeploy
```

and Claude revises the plan. Comments are kept until they're sent, and follow
their lines when the plan changes. When the session isn't in tmux or its prompt
isn't open, the feedback is copied for you to paste.

From inside the session's own tmux window, bind a key to open it as a popup
over the pane (`claudia plan` finds the session in the pane under it):

```tmux
bind P display-popup -E -w 90% -h 85% -b rounded -s 'bg=#282c34' -S 'fg=#c678dd' "$HOME/go/bin/claudia plan"
```

## Teams

With [Teams set up](#teams-setup), the Inbox also lists Microsoft Teams chats
where someone else had the last word, and @mentions of you in any channel you
haven't answered in the thread. They stay until you reply or snooze them with
`x`, even after you've read them in Teams, so nothing slips. `enter` opens the
message in the Teams app; `c` starts a session that reads the conversation and
tells you what it's about and whether you need to do anything. Ask it for a
reply and it drafts one, and sends it only after you OK the text. Replies keep
Markdown code as code, and can carry images (`--image`, shown in the message)
and files (`--file`).

Meeting invites you haven't answered show up too; `c` on one asks accept,
tentative or decline. The brief knows the rest of today's meetings.

With [mail turned on](#outlook-mail), unread Outlook mail that needs you shows
up as well, until you read it. `enter` opens it in Outlook; `c` explains it,
and drafts a reply for you to paste there if you ask.

Review requests posted in your code-review channel are matched to their MRs (a
post can cover several MRs, and an MR can be posted more than once). The Review
row shows a `teams` chip, `teams ✓` once you've replied in the thread, and `T`
opens the post. A review session is told about the post, so when it's done it
proposes a reply or a ✅ for the thread.

## Claude can drive it too

Every session claudia starts or resumes is told about `claudia ctl`, so you can
ask Claude "is this merged yet?" and it checks, answers, clears the item from
your inbox and switches you back to claudia:

```sh
claudia ctl here            # this session's MRs, ticket and inbox items, as JSON
claudia ctl inbox           # the whole inbox
claudia ctl dismiss --here  # snooze this session's inbox items until they change
claudia ctl home [--close]  # back to claudia; --close also ends the session
```

## Commands

```sh
claudia                 # open claudia in its own tmux session
claudia open <link>     # hand a link to claudia, as `u` does
claudia brief           # print a fresh inbox brief
claudia standup         # print fresh standup talking points
claudia keys            # every key action, its current keys and any clashes
claudia update          # install the newest release from GitHub (ctrl+u inside claudia)
claudia version         # the release (or commit) this binary was built from
claudia setup           # build the native notification helper
claudia ctl help        # the commands Claude sessions use, see above
claudia teams help      # Teams: login, waiting, show, reply, react, see below
claudia plan [pane]     # comment on the plan of the session in a tmux pane (default: the active one)
```

## Requirements

- macOS, tmux, Go 1.24+
- [`glab`](https://gitlab.com/gitlab-org/cli), logged in (claudia uses its login)
- Claude Code
- A terminal with a Nerd Font. Ghostty is recommended and has the font built in.
  Other terminals work too: claudia detects the one it runs in, and clicking a
  notification brings that terminal forward. Ticket images need the kitty
  graphics protocol (Ghostty, kitty, WezTerm, Konsole); elsewhere the images key
  is hidden. In iTerm2 use plain `tmux`, not `tmux -CC`.
- Optional: a Swift toolchain for the native notification helper, an Entra app
  for [Teams](#teams-setup)

## Install

```sh
go install github.com/MartyJRE/claudia@latest
claudia setup                # native notifications: builds ~/Applications/Claudia.app (needs Xcode CLT)
```

Each [release](https://github.com/MartyJRE/claudia/releases) also has
prebuilt binaries for macOS and Linux (amd64 and arm64).

### Updates

claudia checks GitHub for a new release every hour and shows `⬆ update` in the
header when there is one. `ctrl+u` (or `claudia update`) lists what's new since
your version, reinstalls with `go install …@latest` and restarts the background
watcher; read the notes while it builds, then `enter` restarts claudia, or
`esc` keeps the running one until you quit. `W` opens the release notes at any
time: `[` and `]` step to the older and newer release, and the one you run is
marked installed.

In `~/.tmux.conf`, to toggle between claudia and the session you came from:

```tmux
bind C if -F '#{==:#{session_name},claudia}' 'switch-client -l' 'new-session -A -s claudia "$HOME/go/bin/claudia ui"'
bind P display-popup -E -w 90% -h 85% -b rounded -s 'bg=#282c34' -S 'fg=#c678dd' "$HOME/go/bin/claudia plan"
set -g allow-passthrough on   # ticket images through tmux
```

Run `claudia` to open it in its own tmux session.

When a Claude session starts waiting on you while you're in another tmux session,
it shows up there as an extra tab. The tab goes away once you've answered and
switched to another tab; the window stays in its repo's session throughout.

Claude windows are named with a Nerd Font icon for what they were started for
(review, fixing threads, a reply, analysis, implementation, a link, or a robot
for anything else), and get a bell after the name while they need you.

Each session claudia starts or resumes without a colour gets one with Claude's
`/color`, picking the one least used among live sessions, so the prompt bars of
sessions running side by side differ. The Sessions list shows it as a dot.

## Configuration

`~/.config/claudia/config.json` (every field is optional). Press `,` to edit it
from inside claudia: text, paths and switches change in place, maps and lists
open as JSON in `$EDITOR`, and `ctrl+s` saves. Fields set by an environment
variable are shown but can't be changed there.

Changes apply while claudia runs, however the file was edited. When it has a
mistake, claudia says what's wrong and keeps the settings it had.

```json
{
  "atlassian_url": "https://your-site.atlassian.net",
  "jira_project": "ABC",
  "ticket_keys": ["ABC", "OPS"],
  "gitlab_host": "gitlab.example.com",
  "code_root": "~/Documents/Code",
  "work_dir": "Work",
  "review_prompt": "/review-mr {urls}",
  "analysis_prompt": "/story-analysis {key}",
  "session_names": {"analysis": "{key}-analysis", "general": "{key}"},
  "keys": {"sessions.close": "ctrl+w", "global.down": ["j", "down"]}
}
```

- `atlassian_url` is your Atlassian site; `jira_project` the project whose
  sprint the team view shows; `ticket_keys` the project keys claudia recognises
  in branches and titles (default: `jira_project`).
- `gitlab_host` defaults to glab's configured host.
- Claude profiles: every `~/.claude` and `~/.claude-<name>` dir with sessions is
  picked up (named `default` and `<name>`). Name them yourself with
  `"profiles": {"work": "~/.claude-work", "personal": "~/.claude"}`.
- `work_dir` is the folder under `code_root` whose repos are listed first and
  started with the `work` profile (`work_profile` to pick another); other repos
  use `personal` if it exists.
- `personal_dir` is the folder under `code_root` where `n`'s new GitHub repos go.
- `assistant_dir` is where `@`'s assistant, and `c` on a mention, message or mail
  whose repo isn't known, start unless you pick another dir; it needn't be a repo
  (default `code_root`).
- `vault`: an Obsidian vault, e.g. `"~/Documents/Notes"`; `vault_projects` is its
  folder with one subfolder per ticket (default `01 - Projects`).
- `remote_control`: profiles whose sessions start with Remote Control, e.g. `["work"]`.
- `review_prompt`, `analysis_prompt` and `implementation_prompt` let you point
  at your own skills; the defaults are plain prompts.
- `session_names` names sessions per intent: `analysis`, `implementation`,
  `general`, `continue`, `test`, `review`, `fix`, `reply`. `{key}`, `{summary}`
  and `{verb}` are filled in. Without it, sessions are named `<verb>: <summary>`.
- `tabs` lists the tabs shown, in order, e.g. `["Inbox", "Sessions", "Review",
  "My MRs", "Usage"]`; digits follow that order. Without it, every tab but the
  Board shows.
- `board.statuses` pins tickets in a Jira status to a Board column, e.g.
  `{"Ready for QA": "QA", "Blocked": "Up next"}`, over the column claudia works out.
- `brief_every` is how often the Inbox brief is rewritten (default `2h`, `off`
  to disable).
- `rounded_pills: false` draws pills and tabs square, for fonts without the Nerd
  Font half circles. Ghostty ships those, so the default is rounded.
- `terminal` pins the terminal app claudia runs in, e.g. `"iTerm2"`, for when
  detection gets it wrong. The default, `auto`, uses the app behind your tmux
  client and falls back to Ghostty.
- `animations: false` keeps the status glyphs and loading spinners still. While
  they're on, claudia redraws about eight times a second, and only while
  something on screen moves.
- `workers`: claudia's own headless `claude -p` runs (the brief and session
  summaries) still register with Claude Code while they run. By default
  (`hidden`) claudia leaves them out everywhere; `top` or `bottom` lists them
  dim in a folded group at that end of the Sessions tab, with nothing to jump
  to or kill. `CLAUDIA_WORKERS` overrides it.
- `standup.meeting`, `standup.time` and `standup.language`: a word in your
  standup's calendar title, when it is for when the calendar can't tell, and
  the language of the talking points; see [Standup](#standup).
- `keys` rebinds any key outside text input: an action name to a key or a list
  of keys. `claudia keys` lists every action with its current keys and points out
  clashes. claudia also flags clashes when it starts.

Credentials stay in the environment: `ATLASSIAN_EMAIL` and `ATLASSIAN_API_TOKEN`
(an [Atlassian API token](https://id.atlassian.com/manage-profile/security/api-tokens)).
These variables override their config fields: `ATLASSIAN_BASE_URL`
(`atlassian_url`), `CLAUDIA_JIRA_PROJECT`, `CLAUDIA_JIRA_KEYS` (comma-separated
`ticket_keys`), `CLAUDIA_GITLAB_HOST`, `CLAUDIA_CODE_ROOT`, `CLAUDIA_PREFER`
(`work_dir`) and `CLAUDIA_WORKERS`.

Plan limits come from Claude Code's status line. Add this to your status line
script to hand them to claudia:

```sh
if limits=$(jq -ce 'select(.rate_limits) | {rate_limits, at: now}' <<< "$input" 2>/dev/null); then
  out="${XDG_STATE_HOME:-$HOME/.local/state}/claudia"; mkdir -p "$out"
  f="$out/limits-$(basename "${CLAUDE_CONFIG_DIR:-$HOME/.claude}").json"
  printf '%s' "$limits" > "$f.tmp" && mv "$f.tmp" "$f"
fi
```

State and caches live in `~/.local/state/claudia`.

### Teams setup

claudia reads and writes Teams through Microsoft Graph as you, with an Entra app
registration of your own:

1. Register an app (single tenant) and turn on **Allow public client flows**
   under Authentication.
2. Give it the delegated Microsoft Graph permissions `User.Read`,
   `Chat.ReadWrite`, `ChannelMessage.Read.All`, `ChannelMessage.Send`,
   `Team.ReadBasic.All`, `Channel.ReadBasic.All`, `Calendars.ReadWrite` and
   `offline_access`, and have an admin grant consent (`ChannelMessage.Read.All`
   always needs one). Optional ones turn on more: `Mail.Read` for mail in the
   Inbox, `Chat.Create` and `User.ReadBasic.All` for `chat` and `who`, and
   `Files.ReadWrite.All` for `--file` and `download`. Sign-in asks for whatever
   the app has been granted, so a permission still waiting on an admin never
   breaks it; the feature that needs it says so, the rest works. Run
   `claudia teams login` again once a new one is granted.
3. Add it to the config and sign in once:

```json
"teams": {
  "tenant": "<directory (tenant) id>",
  "client_id": "<application (client) id>",
  "me": "Your Teams Name",
  "team_id": "<team id>",
  "channel_id": "<code-review channel id>"
}
```

```sh
claudia teams login       # device code; the token is kept in claudia's state dir
claudia teams channels    # your teams and channels, to fill in team_id / channel_id
```

`team_id` and `channel_id` are only for the review channel; chats and mentions
work without them. `me` tells your replies apart from others'.

#### Outlook mail

Mail shows up once `teams.mail` is set and the app has `Mail.Read`:

```json
"mail": {
  "direct": true,
  "rules": [{"from": "boss@example.com"}, {"subject": "approval needed"}]
}
```

`direct` (on by default) lists mail with you in To that Outlook files as
Focused; each rule lists mail whose sender (address or name) and subject
contain what it sets, whoever it was sent to.
Only unread mail from the last two weeks counts.

```sh
claudia teams waiting                       # chats, @mentions, invites and mail waiting on you, as JSON
claudia teams show <ref>                    # the conversation, oldest first, with its files
claudia teams posts [--mr <url>]            # review-channel posts, or the ones about an MR; my_reactions are yours
claudia teams reply <ref|mr-url> <text>     # into the chat or thread
claudia teams react <ref|mr-url> ✅
claudia teams unreact <ref|mr-url> ✅       # take your reaction off
claudia teams chat <who>[,<who>] <text>     # start a chat (names or emails); several make a group
claudia teams post <Team/Channel> <text>    # start a new thread in a channel
claudia teams who <name|email>              # find a person
claudia teams download <file-url> [dir]     # save a file shared in Teams
claudia teams calendar [days]               # your meetings from now
claudia teams respond <event-ref> accept|tentative|decline [comment]
```

`reply`, `chat` and `post` take `--file <path>` (repeatable): files go to your
OneDrive's Teams chat folder for a chat, or the channel's own files folder.
`--image <path>` (repeatable; PNG, JPEG or GIF) shows the image in the message
itself, like a pasted screenshot, and needs no file permission.

## Contributing

Found a bug or have an idea? [Open an issue](https://github.com/MartyJRE/claudia/issues/new/choose).
To work on claudia itself, see [CONTRIBUTING.md](CONTRIBUTING.md): the local
checks, how releases are cut, the tmux tests and the screenshots. Security
issues go through [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE)
