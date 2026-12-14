package ui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/MartyJRE/claudia/internal/claude"
	"github.com/MartyJRE/claudia/internal/flow"
	"github.com/MartyJRE/claudia/internal/repos"
)

// The Flows tab draws every ticket's way through its workflow as a track, or
// in the cockpit one ticket's steps under each other.

type flowRow struct {
	flow    flow.Flow
	key     string
	summary string
	p       flow.Progress
	first   time.Time
	cost    float64
}

func (r flowRow) id() string { return r.flow.ID + ":" + r.key }

// queued: it only waits in the workflow's queue.
func (r flowRow) queued() bool { return !r.p.Started() }

const finishedFor = 12 * time.Hour // a finished ticket stays listed without d

// flowRows is each workflow's tickets, the newest to start first, then those
// in its queue.
func (m *Model) flowRows(match func(...string) bool) []flowRow {
	var out []flowRow
	for _, f := range flow.All() {
		n := len(out)
		var listed []string
		for _, key := range m.flows.Tickets(f.ID) {
			is := m.ix.Issues[key]
			r := flowRow{flow: f, key: key, summary: is.Summary, p: m.progress(f, key)}
			listed = append(listed, key)
			if !r.p.Started() {
				continue
			}
			over := r.p.Finished() && time.Since(r.p.At().Run.Finished) > finishedFor || is.Category == "done"
			if over && !m.flowsDone || !match(f.Label, key, is.Summary, r.p.At().Step.Name) {
				continue
			}
			var sess []string
			for _, run := range m.flows.Runs {
				if run.Flow == f.ID && run.Ticket == key {
					sess = append(sess, run.Session)
					if r.first.IsZero() {
						r.first = run.Started
					}
				}
			}
			if r.first.IsZero() {
				r.first = r.p.At().Run.Started
			}
			for _, c := range m.ledger.Sessions(key) {
				if slices.Contains(sess, c.ID) {
					r.cost += c.USD
				}
			}
			out = append(out, r)
		}
		slices.SortStableFunc(out[n:], func(a, b flowRow) int { return b.first.Compare(a.first) })
		for _, is := range m.jira.Queues[f.ID] {
			if !slices.Contains(listed, is.Key) && match(f.Label, is.Key, is.Summary) {
				out = append(out, flowRow{flow: f, key: is.Key, summary: is.Summary, p: m.progress(f, is.Key)})
			}
		}
	}
	return out
}

// flowUsage is the fullest plan window of the profile the flow runs on, -1
// when claudia can't tell.
func (m *Model) flowUsage(f flow.Flow) float64 {
	dir := cmp.Or(f.Dir, repos.Root()+"/"+getConfig().WorkDir+"/x")
	p, err := f.ProfileIn(dir, m.store.Profiles)
	if err != nil {
		return -1
	}
	l, ok := claude.ReadLimits(p.LimitsFile())
	if !ok {
		return -1
	}
	if used, known := l.Used(time.Now()); known {
		return used
	}
	return -1
}

func (m *Model) currentFlow() (flowRow, bool) {
	i := m.cur[vFlows].pos
	if i < 0 || i >= len(m.vis.flows) {
		return flowRow{}, false
	}
	return m.vis.flows[i], true
}

func (m *Model) flowsNeed() int {
	n := 0
	for _, r := range m.vis.flows {
		if r.p.NeedsYou() {
			n++
		}
	}
	return n
}

func (m *Model) keyFlows(k string) (tea.Model, tea.Cmd) {
	act := m.action(k)
	switch act {
	case "flows.done":
		m.flowsDone = !m.flowsDone
		m.refilter()
		return m, nil
	case "flows.pause":
		s, err := m.flowDB()
		if err == nil {
			err = s.SetPaused(!m.flows.Paused())
		}
		if err != nil {
			m.setFlash(err.Error(), true)
			return m, nil
		}
		m.loadFlows()
		if m.flows.Paused() {
			m.setFlash("automatic steps are paused, what runs carries on", false)
		} else {
			m.setFlash("automatic steps may start again", false)
		}
		return m, nil
	}
	r, ok := m.currentFlow()
	if !ok {
		return m, nil
	}
	switch act {
	case "flows.cockpit":
		m.flowOpen = !m.flowOpen
	case "flows.session":
		if r.queued() {
			return m.pickStep(r.flow, r.key, r.summary)
		}
		it := inboxItem{ticket: r.key, flow: r.p}
		if g := r.p.At(); g.State == flow.Todo {
			if g, ok := r.p.Before(); ok {
				if s, ok := m.sessionByID(g.Run.Session); ok {
					return m.jumpTo(s)
				}
			}
		}
		return m.openFlowItem(it)
	case "flows.claude", "flows.claude_bg":
		if r.p.NeedsYou() {
			return m.claudeForFlow(inboxItem{ticket: r.key, flow: r.p})
		}
		return m.pickStep(r.flow, r.key, r.summary)
	case "flows.open":
		if m.atl != nil {
			return m, openURL(m.atl.IssueURL(r.key))
		}
	case "flows.mr":
		if mrs := m.ix.TicketMRs[r.key]; len(mrs) > 0 {
			return m, openURL(mrs[0].WebURL)
		}
		m.setFlash("no MR on "+r.key+" yet", true)
	case "flows.ticket":
		return m.gotoTicket(r.key)
	}
	return m, nil
}

func (m *Model) flowsSubtitle() string {
	var running, needs, queued int
	for _, r := range m.vis.flows {
		switch {
		case r.queued():
			queued++
		case r.p.NeedsYou():
			needs++
		case r.p.At().State == flow.Running:
			running++
		}
	}
	s := fmt.Sprintf("workflows · %d running · %d waiting on you · %d queued", running, needs, queued)
	if m.flowsDone {
		s += " · incl. finished"
	}
	view := " one ticket"
	if m.flowOpen {
		view = " all tickets"
	}
	return sDim.Render(s) + "  " + sKey.Render(m.key("flows.cockpit")) + sDim.Render(view+"  ") + sKey.Render(m.key("flows.done")) + sDim.Render(" finished")
}

// clock is seconds for the animations, standing still when they're off.
func (m *Model) clock() float64 {
	if !getConfig().Animations() {
		return 0
	}
	return float64(m.frame) * 0.12
}

var stageColor = map[string]rgb{flow.Done: cGreen, flow.Running: cBlue, flow.Waiting: cYellow, flow.Approve: cYellow, flow.Failed: cRed, flow.Todo: cDim, flow.Skipped: cDim, flow.Elsewhere: cDim}

// lit is the state's colour, breathing while the step runs or needs you.
func (m *Model) lit(state string) rgb {
	c := stageColor[state]
	if state != flow.Running && state != flow.Waiting && state != flow.Approve {
		return c
	}
	to := cBright
	if c == cYellow {
		to = cOrange
	}
	return mix(c, to, 0.5-0.5*math.Cos(m.clock()*3))
}

func runTime(d time.Duration) string {
	d = max(0, d)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%d:%02d", int(d.Minutes()), int(d.Seconds())%60)
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh%02d", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// spanText is how long a finished step took.
func spanText(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Round(time.Minute).Minutes()))
	}
	return runTime(d)
}

// stageTime is the step's time, or a word for a step without one.
func stageTime(g flow.Stage) string {
	switch g.State {
	case flow.Running:
		if g.Run.Started.IsZero() {
			return "running"
		}
		return runTime(time.Since(g.Run.Started))
	case flow.Done, flow.Failed:
		if g.Run.Started.IsZero() || g.Run.Finished.IsZero() || !g.Run.Finished.After(g.Run.Started) {
			return g.State
		}
		return spanText(g.Run.Finished.Sub(g.Run.Started))
	case flow.Waiting, flow.Approve:
		return "your turn"
	case flow.Elsewhere:
		return "waiting"
	case flow.Skipped:
		return "skipped"
	}
	return ""
}

func (m *Model) glyphOf(state string) string {
	if state == flow.Running {
		return m.spin()
	}
	return stageGlyph[state]
}

// statusPill says where the ticket is.
func (m *Model) statusPill(c *canvas, x, y, w int, r flowRow) {
	g := r.p.At()
	text, col := "", m.lit(g.State)
	switch {
	case r.queued():
		c.put(x, y, cut("in the queue", w), cDim)
		return
	case r.p.Finished():
		text, col = "done", mix(cGreen, cBlack, 0.35)
	case g.State == flow.Approve:
		text = "approve " + g.Step.Name
	case g.State == flow.Waiting:
		text = g.Step.Name + " asks"
	case g.State == flow.Failed:
		text = g.Step.Name + " failed"
	case g.State == flow.Elsewhere:
		text = g.Step.Name + " waits"
	case g.State == flow.Running:
		text = m.spin() + " " + g.Step.Name + " " + stageTime(g)
	default:
		c.put(x, y, cut("next: "+g.Step.Name, w), cText)
		return
	}
	c.pill(x, y, " "+cut(text, w-4)+" ", col)
}

func (m *Model) station(c *canvas, x, y int, state string) {
	switch state {
	case flow.Todo, flow.Skipped:
		c.put(x, y, stageGlyph[state], cDim)
	default:
		c.pill(x-2, y, " "+m.glyphOf(state)+" ", m.lit(state))
	}
}

// rail joins two stations: solid once the first is behind, with light running
// along it while the next one works.
func (m *Model) rail(c *canvas, x0, x1, y int, passed bool, from, to string, down bool) {
	n := x1 - x0
	for i := range max(0, n) {
		ch, col := "╌", cGrey
		if down {
			ch = "┆"
		}
		at := float64(i) / float64(max(1, n))
		if passed && to != flow.Todo {
			ch = "━"
			if down {
				ch = "┃"
			}
			a, b := stageColor[from], stageColor[to]
			if from == flow.Skipped {
				a = cGreen
			}
			if to == flow.Skipped {
				b = cGreen
			}
			col = mix(a, b, at)
			if to == flow.Running {
				speed, period := 18.0, 14.0
				if down {
					speed, period = 4, 4
				}
				phase := math.Mod(float64(i)-m.clock()*speed, period)
				if phase < 0 {
					phase += period
				}
				col = mix(mix(col, cBlack, 0.5), cBright, (phase/period-0.35)*1.1)
			}
		}
		if down {
			c.put(y, x0+i, ch, col)
		} else {
			c.put(x0+i, y, ch, col)
		}
	}
}

// passed: the ticket got past stage i.
func passed(p flow.Progress, i int) bool {
	if !p.Started() {
		return false
	}
	next, more := p.Next()
	return !more || i < next
}

// trackLayout is where a workflow's stations stand; ok is false when they
// don't fit the width.
type trackLayout struct {
	xs     []int
	right  int // where the status column starts
	status int
}

func layTracks(f flow.Flow, stages []flow.Stage, w int) (trackLayout, bool) {
	l := trackLayout{status: 36}
	if w < 110 {
		l.status = 28
	}
	l.right = w - l.status - 2
	if len(stages) == 0 {
		return l, true
	}
	longest := 0
	for _, g := range stages {
		longest = max(longest, len([]rune(g.Step.Name)))
	}
	half := func(i int) int { return len([]rune(stages[i].Step.Name))/2 + 1 }
	from := max(16, len([]rune(f.Label))+8+half(0))
	to := l.right - max(6, half(len(stages)-1)) - 2
	gap := 0
	if len(stages) > 1 {
		gap = (to - from) / (len(stages) - 1)
		if gap < max(12, longest+2) {
			return l, false
		}
	}
	for i := range stages {
		l.xs = append(l.xs, from+i*gap)
	}
	return l, to >= from
}

// flowSheet is the list drawn whole, to be scrolled past the window.
type flowSheet struct {
	c       *canvas
	top, to []int // each row's lines
}

func (m *Model) drawFlows(tall bool) flowSheet {
	w := m.width
	h := 1
	for range m.vis.flows {
		h += 4
	}
	h += 6 * len(flow.All())
	s := flowSheet{c: newCanvas(w, h)}
	c, y := s.c, 0
	sel := m.cur[vFlows].pos
	for _, f := range flow.All() {
		var rows []int
		var stages []flow.Stage
		for i, r := range m.vis.flows {
			if r.flow.ID == f.ID {
				rows = append(rows, i)
				if len(r.p.Stages) > len(stages) {
					stages = r.p.Stages
				}
			}
		}
		if stages == nil {
			stages = m.flows.Progress(f, flow.Ticket{}).Stages
		}
		l, fits := layTracks(f, stages, w)
		tracks := tall && fits
		x := c.pill(2, y, " "+f.Label+" ", cCyan)
		if tracks {
			for i, g := range stages {
				n := len([]rune(g.Step.Name))
				c.put(l.xs[i]-n/2, y, g.Step.Name, cText, true)
				if i < len(f.Steps) {
					rule := []rune(startText[g.Step.Start])
					c.put(l.xs[i]-len(rule)/2, y+1, string(rule), mix(cDim, cBlack, 0.25))
				}
			}
			y++
		}
		if err := m.flowErrs[f.ID]; err != "" {
			c.put(x+1, y+1, cut(err, w-x-3), cRed)
			y++
		}
		y += 2
		if len(rows) == 0 {
			c.put(4, y, "no tickets yet: "+m.key("jira.claude")+" on one that fits starts it", cDim)
			y += 2
			continue
		}
		queue := false
		for _, i := range rows {
			r := m.vis.flows[i]
			if r.queued() && !queue {
				queue = true
				c.put(4, y, "queue", cDim, true)
				y++
			}
			lines := 1
			if tracks && !r.queued() {
				lines = 4
			}
			s.top, s.to = append(s.top, y), append(s.to, y+lines)
			on := i == sel
			if on {
				c.fill(1, y, w-2, lines, cPanel)
				for j := range lines {
					c.put(1, y+j, "▌", mix(cPurple, cBlue, float64(j)/4))
				}
			}
			m.drawFlowRow(c, y, r, l, lines > 1, on)
			y += lines
		}
		y++
	}
	c.h = min(c.h, y)
	return s
}

func (m *Model) drawFlowRow(c *canvas, y int, r flowRow, l trackLayout, tracks, on bool) {
	col := cText
	if on {
		col = cBright
	}
	c.put(4, y, r.key, cPurple, true)
	name := 5 + max(8, len(r.key))
	cost := ""
	if r.cost > 0 {
		cost = money(r.cost)
	}
	if !tracks {
		marks := 0
		if !r.queued() {
			marks = 2*len(r.p.Stages) + 2
		}
		c.put(name, y, cut(r.summary, l.right-name-marks-2), col, on)
		x := l.right - marks
		for _, g := range r.p.Stages[:marks/2-min(1, marks/2)] {
			x = c.put(x, y, m.glyphOf(g.State)+" ", m.lit(g.State))
		}
		m.statusPill(c, l.right, y, l.status-9, r)
		c.put(c.w-2-len(cost), y, cost, cGreen)
		return
	}
	c.put(name, y, cut(r.summary, c.w-name-3), col, on)
	for i, g := range r.p.Stages {
		if i > 0 {
			m.rail(c, l.xs[i-1]+2, l.xs[i]-1, y+1, passed(r.p, i-1), r.p.Stages[i-1].State, g.State, false)
		}
	}
	for i, g := range r.p.Stages {
		m.station(c, l.xs[i], y+1, g.State)
		t := stageTime(g)
		tc := cDim
		if g.State == flow.Running || g.State == flow.Failed || g.State == flow.Waiting || g.State == flow.Approve {
			tc = stageColor[g.State]
		}
		c.put(l.xs[i]-len(t)/2, y+2, t, tc)
	}
	m.statusPill(c, l.right, y+1, l.status-9, r)
	c.put(c.w-2-len(cost), y+1, cost, cGreen)
}

func (m *Model) listFlows(h int) string {
	if len(flow.All()) == 0 || h < 1 {
		return strings.Repeat("\n", max(0, h-1))
	}
	var lines []string
	if m.flowOpen && len(m.vis.flows) > 0 {
		lines = m.viewCockpit(h)
	} else {
		lines = m.viewPipelines(h)
	}
	for len(lines) < h {
		lines = append(lines, "")
	}
	return strings.Join(lines[:h], "\n")
}

func (m *Model) viewPipelines(h int) []string {
	s := m.drawFlows(true)
	panel := min(15, h-s.c.h-1)
	if panel < 8 {
		panel = 0
	}
	if s.c.h > h {
		s = m.drawFlows(false)
	}
	// Without the panels a line still says what the selected ticket is about.
	strip := 0
	if panel == 0 && h > 6 {
		strip = 2
	}
	view := h - panel - strip
	from := 0
	if i := m.cur[vFlows].pos; s.c.h > view && i >= 0 && i < len(s.top) {
		from = min(max(0, s.to[i]-view+1), s.c.h-view)
		// The heading stays in sight as long as the selected row does.
		if s.to[i] <= view {
			from = 0
		}
	}
	lines := s.c.lines(from, from+view)
	for len(lines) < view {
		lines = append(lines, "")
	}
	if strip > 0 {
		c := newCanvas(m.width, strip)
		m.drawStrip(c, strip-1)
		return append(lines, c.lines(0, strip)...)
	}
	if panel == 0 {
		return lines
	}
	c := newCanvas(m.width, panel)
	m.drawPanels(c, 0, panel)
	return append(lines, c.lines(0, panel)...)
}

// drawStrip is the selected ticket in a line: what it waits for or does, and
// what c would do.
func (m *Model) drawStrip(c *canvas, y int) {
	r, ok := m.currentFlow()
	if !ok {
		return
	}
	g := r.p.At()
	x := c.put(2, y, r.key+"  ", cPurple, true)
	act := m.flowAction(r)
	room := c.w - x - 2
	if act != "" {
		room -= len([]rune(act)) + 8
	}
	if text, _, pending := r.p.Pending(); pending {
		x = c.put(x, y, cut(oneLine(text), room), stageColor[g.State])
	} else if !r.queued() {
		x = c.put(x, y, cut(cmp.Or(m.held(r), g.Step.Name+": "+m.stepText(g)), room), cText)
	}
	if act != "" {
		x = c.pill(x+2, y, m.key("flows.claude"), cPurple)
		c.put(x+1, y, cut(act, c.w-x-2), cBright)
	}
}

// drawPanels is the selected ticket's activity beside the limits.
func (m *Model) drawPanels(c *canvas, y, h int) {
	r, ok := m.currentFlow()
	w := c.w - 2
	if c.w >= 110 {
		w = c.w * 6 / 10
		f := flow.All()[0]
		if ok {
			f = r.flow
		}
		m.drawLimits(c, w+2, y, c.w-w-3, h, f)
	}
	if ok {
		m.drawActivity(c, 1, y, w, h, r)
	} else {
		c.box(1, y, w, h, cGrey, "", cText)
	}
}

// drawActivity is what the ticket's session does right now, else what its
// steps came to and what c would do.
func (m *Model) drawActivity(c *canvas, x, y, w, h int, r flowRow) {
	g := r.p.At()
	title := r.key + " · " + g.Step.Name
	edge, tc := mix(stageColor[g.State], cBlack, 0.45), stageColor[g.State]
	switch {
	case r.queued():
		title, edge, tc = r.key+" · in the queue", cGrey, cText
	case r.p.Finished():
		title, edge, tc = r.key+" · done", cGrey, cGreen
	}
	c.box(x, y, w, h, edge, title, tc)
	sess, found := m.sessionByID(g.Run.Session)
	if g.State == flow.Running && found && sess.live() {
		if !sess.needsYou() {
			m.drawCalls(c, x+3, y+1, w-6, h-2, sess)
			return
		}
		c.put(x+3, y+2, "◆ "+cut("its session waits on a prompt, "+m.key("flows.session")+" goes there", w-8), cYellow, true)
	}
	row, last := y+2, y+h-3
	for _, s := range r.p.Stages {
		show := s.State == flow.Done || s.State == flow.Failed || s.State == flow.Waiting || s.State == flow.Elsewhere || s.State == flow.Running
		if !show || row > last-1 || g.State == flow.Running && found && sess.needsYou() {
			continue
		}
		c.put(x+3, row, stageGlyph[s.State]+" "+s.Step.Name, stageColor[s.State], true)
		text := s.Run.Text
		if text == "" {
			text = map[string]string{flow.Done: "done", flow.Running: "running, claudia sees no session of it"}[s.State]
		}
		col, room := cText, 1
		if s.State != flow.Done {
			room = max(1, last-row)
			if s.State == flow.Failed {
				col = cRed
			}
		}
		const tx = 18
		for _, line := range wrap(text, w-tx-3, room) {
			c.put(x+tx, row, line, col)
			row++
		}
	}
	if why := m.held(r); why != "" && row <= last {
		c.put(x+3, row, cut(why, w-6), cDim)
	}
	if act := m.flowAction(r); act != "" && h > 5 {
		col := cPurple
		if r.p.NeedsYou() {
			col = cYellow
		}
		z := c.pill(x+3, y+h-2, " "+m.key("flows.claude")+" ", col)
		c.put(z+1, y+h-2, cut(act, x+w-z-4), cBright, true)
	}
}

// held says why the ticket's automatic next step hasn't started.
func (m *Model) held(r flowRow) string {
	g := r.p.At()
	if r.queued() || g.State != flow.Todo || g.Step.Start != flow.Auto {
		return ""
	}
	room := flow.Room{Usage: m.flowUse[r.flow.ID]}
	room.Running, room.UnderWay = m.flows.Load(r.flow, m.flowTicket)
	if d := m.flows.May(r.flow, m.flowTicket(r.key), false, room); !d.OK {
		return g.Step.Name + " is held back: " + d.Why
	}
	return g.Step.Name + " starts any moment"
}

// flowAction is what c does on the ticket.
func (m *Model) flowAction(r flowRow) string {
	g := r.p.At()
	own := slices.ContainsFunc(r.flow.Steps, func(s flow.Step) bool { return s.Name == g.Step.Name })
	switch {
	case r.p.Finished():
		return "run a step again"
	case g.State == flow.Waiting:
		if _, ok := m.sessionByID(g.Run.Session); ok {
			return "answer in its session"
		}
		return "draft an answer"
	case !own:
		return ""
	case g.State == flow.Approve:
		return "approve and start " + g.Step.Name
	case g.State == flow.Failed:
		return "try " + g.Step.Name + " again"
	case g.State == flow.Running:
		return ""
	}
	return "start " + g.Step.Name
}

// drawCalls lists the session's latest tool calls, the newest at the bottom.
func (m *Model) drawCalls(c *canvas, x, y, w, h int, r row) {
	if r.Transcript == nil || len(r.Recent) == 0 {
		c.put(x, y+1, cut("started, nothing to show yet", w), cDim)
		return
	}
	calls := r.Recent[max(0, len(r.Recent)-h):]
	for i, call := range calls {
		near := float64(i+1) / float64(len(calls))
		newest := i == len(calls)-1
		vc := cCyan
		if call.Verb == "editing" {
			vc = cYellow
		} else if call.Verb == "delegating" {
			vc = cPurple
		}
		row := y + i
		c.put(x, row, cut(call.Verb, 11), mix(cBlack, vc, 0.35+0.65*near), newest)
		col := mix(cBlack, cText, 0.3+0.7*near)
		if newest {
			col = cBright
		}
		ago := age(call.At)
		end := c.put(x+12, row, cut(oneLine(call.Detail), w-20), col)
		c.put(x+w-len(ago), row, ago, mix(cBlack, cDim, 0.3+0.7*near))
		if newest && int(m.clock()*2)%2 == 0 {
			c.put(end, row, "▌", cBlue)
		}
	}
}

func (m *Model) drawLimits(c *canvas, x, y, w, h int, f flow.Flow) {
	title, tc := "limits", cText
	if m.flows.Paused() {
		title, tc = "automatic steps paused", cYellow
	}
	c.box(x, y, w, h, cGrey, title, tc)
	label := func(row int, s string) { c.put(x+3, y+row, s, cDim) }
	lx := x + 16
	label(2, "plan usage")
	if used, limit := m.flowUse[f.ID], f.Usage(); used < 0 {
		c.put(lx, y+2, cut("shown once its profile draws a status line", w-18), cDim)
	} else {
		text := fmt.Sprintf("%.0f%%", used)
		bar := w - 19 - 14
		for i := range max(0, bar) {
			at := float64(i) / float64(bar) * 100
			if at < used {
				c.put(lx+i, y+2, "█", mix(cGreen, cYellow, at/float64(max(1, limit))))
			} else {
				c.put(lx+i, y+2, "░", cGrey)
			}
		}
		if limit < 100 {
			c.put(lx+bar*limit/100, y+2, "┃", cRed, true)
			text += fmt.Sprintf(" of %d", limit)
		}
		c.put(lx+max(0, bar)+1, y+2, text, cBright, true)
	}
	running, sum := 0, 0.0
	var sess []row
	for _, r := range m.vis.flows {
		if r.flow.ID != f.ID {
			continue
		}
		sum += r.cost
		if g := r.p.At(); g.State == flow.Running {
			running++
			if s, ok := m.sessionByID(g.Run.Session); ok {
				sess = append(sess, s)
			}
		}
	}
	label(4, "running")
	px := lx
	for i := range min(8, max(f.Running(), running)) {
		if i < running {
			px = c.put(px, y+4, "● ", m.lit(flow.Running))
		} else {
			px = c.put(px, y+4, "○ ", cDim)
		}
	}
	if slices.ContainsFunc(f.Steps, func(s flow.Step) bool { return s.Start == flow.Auto }) {
		c.put(px+1, y+4, cut(fmt.Sprintf("automatic up to %d", f.Running()), x+w-px-3), cDim)
	}
	if h > 7 {
		label(6, "cost")
		c.put(lx, y+6, money(sum), cGreen, true)
	}
	if h > 10 {
		label(8, "tokens/min")
		m.drawRate(c, lx, y+8, w-19, sess)
	}
}

// drawRate is the sessions' output tokens over the last minutes, two rows high.
func (m *Model) drawRate(c *canvas, x, y, w int, sess []row) {
	n := min(60, max(0, w))
	now := time.Now().Unix() / 60
	rate := make([]int, n)
	peak := 0
	for _, s := range sess {
		if s.Transcript == nil {
			continue
		}
		for _, q := range s.Spent {
			if i := n - 1 - int(now-q.At); i >= 0 && i < n {
				rate[i] += q.Output
				peak = max(peak, rate[i])
			}
		}
	}
	blocks := []rune(" ▁▂▃▄▅▆▇█")
	for i, v := range rate {
		at := 0.0
		if peak > 0 {
			at = float64(v) / float64(peak)
		}
		level := int(math.Ceil(at * 16))
		col := mix(cBlue, cPurple, at)
		c.put(x+i, y, string(blocks[min(8, max(0, level-8))]), col)
		if level == 0 {
			c.put(x+i, y+1, "▁", cGrey)
		} else {
			c.put(x+i, y+1, string(blocks[min(8, level)]), col)
		}
	}
}

// viewCockpit is the tickets on the left and the selected one's steps under
// each other, with its activity beside them.
func (m *Model) viewCockpit(h int) []string {
	c := newCanvas(m.width, h)
	r, _ := m.currentFlow()
	limits := 0
	if h >= 44 {
		limits = 11
	}
	body := h - limits
	left := 0
	if c.w >= 110 {
		left = c.w * 36 / 100
		m.drawTickets(c, 1, 0, left-1, body)
	}
	x := left + 2
	w := c.w - x - 1
	c.put(x+1, 0, r.key, cPurple, true)
	c.put(x+3+len(r.key), 0, cut(r.summary, w-len(r.key)-4), cBright, true)
	steps, beside := w, c.w >= 150
	if beside {
		steps = w / 2
	}
	used := m.drawSteps(c, x, 2, steps, body-2, r)
	if beside {
		m.drawActivity(c, x+steps+1, 2, w-steps-1, max(8, min(body-2, max(used, 16))), r)
	} else if rest := body - 3 - used; rest >= 6 {
		m.drawActivity(c, x, 3+used, w, min(rest, 15), r)
	}
	if limits > 0 {
		m.drawLimits(c, 1, body, c.w-2, limits, r.flow)
	}
	return c.lines(0, h)
}

func (m *Model) drawTickets(c *canvas, x, y, w, h int) {
	c.box(x, y, w, h, cGrey, "tickets", cCyan)
	const each = 3
	fit := max(1, (h-2)/each)
	sel := m.cur[vFlows].pos
	from := max(0, min(sel-fit/2, len(m.vis.flows)-fit))
	for i := from; i < min(len(m.vis.flows), from+fit); i++ {
		r := m.vis.flows[i]
		row := y + 1 + (i-from)*each
		on := i == sel
		col := cText
		if on {
			col = cBright
			c.fill(x+1, row, w-2, 2, cPanel)
			c.put(x+1, row, "▌", cPurple)
			c.put(x+1, row+1, "▌", mix(cPurple, cBlue, 0.5))
		}
		cost := ""
		if r.cost > 0 {
			cost = money(r.cost)
		}
		c.put(x+3, row, r.key, cPurple, true)
		c.put(x+4+max(8, len(r.key)), row, cut(r.summary, w-max(8, len(r.key))-8-len(cost)), col, on)
		c.put(x+w-2-len(cost), row, cost, cGreen)
		pill := min(30, w/2)
		n := len(r.p.Stages)
		if n == 0 {
			continue
		}
		seg := max(2, (w-pill-5)/n)
		for j, g := range r.p.Stages {
			for k := range seg - 1 {
				ch, sc := "━", m.lit(g.State)
				switch g.State {
				case flow.Todo:
					sc = cGrey
				case flow.Skipped:
					ch, sc = "╌", cGrey
				case flow.Running:
					phase := math.Mod(float64(k)-m.clock()*8, float64(seg))
					if phase < 0 {
						phase += float64(seg)
					}
					sc = mix(mix(cBlue, cBlack, 0.4), cBright, phase/float64(seg)-0.3)
				}
				c.put(x+3+j*seg+k, row+1, ch, sc)
			}
		}
		m.statusPill(c, x+w-pill-1, row+1, pill-1, r)
	}
}

// drawSteps stacks the steps in the height there is: boxes with rails between
// them, boxes alone, or a line each. It returns the lines it took.
func (m *Model) drawSteps(c *canvas, x, y, w, h int, r flowRow) int {
	n := len(r.p.Stages)
	if n == 0 {
		return 0
	}
	box, rail := 4, 1
	if n*(box+rail)-rail > h {
		box, rail = 3, 0
	}
	if n*box > h {
		box = 1
	}
	start := y
	for i, g := range r.p.Stages {
		col := m.lit(g.State)
		if g.State == flow.Todo || g.State == flow.Skipped {
			col = cGrey
		}
		name := cText
		if g.State == flow.Todo || g.State == flow.Skipped {
			name = cDim
		} else if g.State != flow.Done {
			name = cBright
		}
		row, tx := y, x+10
		if box > 1 {
			c.box(x, y, w, box, col, "", col)
			row++
		}
		m.station(c, x+5, row, g.State)
		t := stageTime(g)
		c.put(tx, row, cut(g.Step.Name, w-14-len(t)), name, true)
		c.put(x+w-3-len(t), row, t, stageColor[g.State])
		if box > 3 {
			text, tc := m.stepText(g), cText
			switch g.State {
			case flow.Failed:
				tc = cRed
			case flow.Todo, flow.Skipped:
				tc = cDim
			}
			c.put(tx, row+1, cut(text, w-13), tc)
		}
		y += box
		if rail > 0 && i < n-1 {
			m.rail(c, y, y+rail, x+5, passed(r.p, i), g.State, r.p.Stages[i+1].State, true)
			y += rail
		}
	}
	return y - start
}

func (m *Model) stepText(g flow.Stage) string {
	switch g.State {
	case flow.Running:
		if s, ok := m.sessionByID(g.Run.Session); ok && s.working() {
			verb, detail := activity(s)
			return strings.TrimSpace(verb + " " + oneLine(detail))
		}
		return "running"
	case flow.Approve:
		return "waits for your OK"
	case flow.Todo:
		return startText[g.Step.Start]
	case flow.Skipped:
		return "not for this ticket"
	}
	return cmp.Or(oneLine(g.Run.Text), g.State)
}
