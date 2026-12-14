package flow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/MartyJRE/claudia/internal/claude"
	"github.com/MartyJRE/claudia/internal/state"
)

const reportsFile = "cache-flows.json"

var statusTimeout = 20 * time.Second

// Reports is what the flows' status commands said last.
type Reports struct {
	Runs map[string][]Reported `json:"runs"` // by flow
	Errs map[string]string     `json:"errs,omitempty"`
}

func LoadReports() Reports {
	var r Reports
	state.Load(reportsFile, &r)
	return r
}

// All is the reports of the flows still plugged in.
func (r Reports) All(flows []Flow) []Reported {
	var out []Reported
	for _, f := range flows {
		if len(f.Status) > 0 {
			out = append(out, r.Runs[f.ID]...)
		}
	}
	return out
}

// Poll runs every status command and keeps the answers. One that fails leaves
// what it said before, with the error beside it.
func Poll(flows []Flow) error {
	old := LoadReports()
	now := Reports{Runs: map[string][]Reported{}, Errs: map[string]string{}}
	any := false
	for _, f := range flows {
		if len(f.Status) == 0 {
			continue
		}
		any = true
		rs, err := f.poll()
		if err != nil {
			now.Runs[f.ID], now.Errs[f.ID] = old.Runs[f.ID], err.Error()
			continue
		}
		for i := range rs {
			if rs[i].Since.IsZero() {
				rs[i].Since = since(rs[i], old.Runs[f.ID])
			}
		}
		now.Runs[f.ID] = rs
	}
	if !any && len(old.Runs) == 0 {
		return nil
	}
	if err := state.Save(reportsFile, now); err != nil {
		return err
	}
	var errs []error
	for id, e := range now.Errs {
		errs = append(errs, fmt.Errorf("%s: %s", id, e))
	}
	return errors.Join(errs...)
}

// since dates a report that doesn't say: from when claudia first saw it.
func since(r Reported, old []Reported) time.Time {
	i := slices.IndexFunc(old, func(o Reported) bool {
		return o.Ticket == r.Ticket && o.Step == r.Step && o.State == r.State && o.Ask == r.Ask
	})
	if i >= 0 {
		return old[i].Since
	}
	return time.Now()
}

func (f Flow) poll() ([]Reported, error) {
	ctx, cancel := context.WithTimeout(context.Background(), statusTimeout)
	defer cancel()
	c := exec.CommandContext(ctx, f.Status[0], f.Status[1:]...)
	c.WaitDelay = time.Second // a child that keeps the pipe open doesn't hold it up
	if st, err := os.Stat(f.Dir); err == nil && st.IsDir() {
		c.Dir = f.Dir
	}
	var stderr bytes.Buffer
	c.Stderr = &stderr
	out, err := c.Output()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("status took over %s", statusTimeout)
	}
	if err != nil {
		if s := strings.TrimSpace(stderr.String()); s != "" {
			err = errors.New(lastLine(s))
		}
		return nil, fmt.Errorf("status: %w", err)
	}
	var rs []Reported
	if err := json.Unmarshal(out, &rs); err != nil {
		return nil, fmt.Errorf("status didn't print a JSON list: %w", err)
	}
	for i := range rs {
		r := &rs[i]
		r.Flow = f.ID
		if r.Ticket == "" || r.Step == "" || !slices.Contains([]string{Running, Waiting, Done, Failed}, r.State) {
			return nil, fmt.Errorf("status item %d needs a ticket, a step and a state of running, waiting, done or failed", i+1)
		}
	}
	return rs, nil
}

func lastLine(s string) string { return s[strings.LastIndexByte(s, '\n')+1:] }

const (
	startGrace = 90 * time.Second // for a session to show up
	stopGrace  = time.Minute      // between a session stopping and it counting as silent
	// A session goes on working for a moment after it reports; only a later
	// turn means you answered.
	answerGrace = 3 * time.Second
)

const (
	textGone   = "its session ended without saying how it went"
	textSilent = "it stopped without saying how it went"
)

// Settle works out from a run's session whether the run stands otherwise than
// recorded. starting: its claude runs but hasn't registered yet.
func Settle(r Run, live *claude.Live, starting bool, now time.Time) (to, text string, changed bool) {
	switch {
	case r.State == Running && live == nil && !starting:
		if now.Sub(r.Started) > startGrace {
			return Waiting, textGone, true
		}
	case r.State == Running && live != nil && live.Status == claude.StatusIdle:
		if now.Sub(live.Since()) > stopGrace && now.Sub(r.Updated) > stopGrace {
			return Waiting, textSilent, true
		}
	case r.State == Waiting && live != nil && live.Status.Working():
		if live.Since().After(r.Updated.Add(answerGrace)) {
			return Running, "", true
		}
	}
	return "", "", false
}
