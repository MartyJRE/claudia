package flow

import (
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/MartyJRE/claudia/internal/statedb"
)

// What a run of a step can be. Waiting is a question to you.
const (
	Running = "running"
	Waiting = "waiting"
	Done    = "done"
	Failed  = "failed"
)

// ByYou and ByClaudia are who started a run.
const (
	ByYou     = "you"
	ByClaudia = "claudia"
)

// ErrTaken: another process started the same step first.
var ErrTaken = errors.New("the step was started already")

// Run is one go at a step on a ticket.
type Run struct {
	ID       int64
	Ticket   string
	Flow     string
	Step     string
	Round    int
	Session  string
	Dir      string
	State    string
	Text     string // its result, question or error
	By       string
	Started  time.Time
	Updated  time.Time
	Finished time.Time
}

func (r Run) Open() bool { return r.State == Running || r.State == Waiting }

type Store struct{ db *sql.DB }

func Open() (*Store, error) {
	db, err := statedb.Open()
	if err != nil {
		return nil, err
	}
	return &Store{db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Start claims a step: the round given, else the next one. Two processes that
// saw the same state and name the same round can't both get it.
func (s *Store) Start(r Run) (Run, error) {
	now := time.Now()
	r.State, r.Text, r.Started, r.Updated, r.Finished = Running, "", now, now, time.Time{}
	if r.Round == 0 {
		if err := s.db.QueryRow(`SELECT COALESCE(MAX(round), 0) + 1 FROM flow_runs WHERE ticket = ? AND flow = ? AND step = ?`,
			r.Ticket, r.Flow, r.Step).Scan(&r.Round); err != nil {
			return r, err
		}
	}
	res, err := s.db.Exec(`INSERT OR IGNORE INTO flow_runs (ticket, flow, step, round, session, dir, state, started_by, started, updated)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.Ticket, r.Flow, r.Step, r.Round, r.Session, r.Dir, r.State, r.By, statedb.MS(r.Started), statedb.MS(r.Updated))
	if err != nil {
		return r, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return r, ErrTaken
	}
	r.ID, err = res.LastInsertId()
	return r, err
}

// Set records how a run stands.
func (s *Store) Set(id int64, state, text string) error {
	now := time.Now()
	var finished time.Time
	if state == Done || state == Failed {
		finished = now
	}
	res, err := s.db.Exec(`UPDATE flow_runs SET state = ?, text = ?, updated = ?, finished = ? WHERE id = ?`,
		state, text, statedb.MS(now), statedb.MS(finished), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("no such run")
	}
	return nil
}

// Move is Set for a run still in state from, so what a session reported in the
// meantime isn't lost.
func (s *Store) Move(id int64, from, to, text string) error {
	_, err := s.db.Exec(`UPDATE flow_runs SET state = ?, text = ?, updated = ? WHERE id = ? AND state = ?`,
		to, text, statedb.MS(time.Now()), id, from)
	return err
}

// BySession is the session's newest run.
func (s *Store) BySession(session string) (Run, bool) {
	rs := s.query(`WHERE session = ? AND session != '' ORDER BY started DESC, id DESC LIMIT 1`, session)
	if len(rs) == 0 {
		return Run{}, false
	}
	return rs[0], true
}

func (s *Store) ByID(id int64) (Run, bool) {
	rs := s.query(`WHERE id = ?`, id)
	if len(rs) == 0 {
		return Run{}, false
	}
	return rs[0], true
}

// Runs is every run, oldest first.
func (s *Store) Runs() []Run { return s.query(`ORDER BY started, id`) }

func (s *Store) query(where string, args ...any) []Run {
	rows, err := s.db.Query(`SELECT id, ticket, flow, step, round, session, dir, state, text, started_by, started, updated, finished FROM flow_runs `+where, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Run
	for rows.Next() {
		var r Run
		var started, updated, finished int64
		if rows.Scan(&r.ID, &r.Ticket, &r.Flow, &r.Step, &r.Round, &r.Session, &r.Dir, &r.State, &r.Text, &r.By, &started, &updated, &finished) != nil {
			continue
		}
		r.Started, r.Updated, r.Finished = statedb.FromMS(started), statedb.FromMS(updated), statedb.FromMS(finished)
		out = append(out, r)
	}
	return out
}

const pausedKey = "paused"

// carefulKey marks a ticket whose steps all ask first.
func carefulKey(flow, ticket string) string { return "careful:" + flow + ":" + ticket }

func (s *Store) flag(key string, on bool) error {
	if on {
		_, err := s.db.Exec(`INSERT OR IGNORE INTO flow_flags (key) VALUES (?)`, key)
		return err
	}
	_, err := s.db.Exec(`DELETE FROM flow_flags WHERE key = ?`, key)
	return err
}

func (s *Store) SetPaused(on bool) error { return s.flag(pausedKey, on) }

func (s *Store) SetCareful(flow, ticket string, on bool) error {
	return s.flag(carefulKey(flow, ticket), on)
}

// State is the runs and flags as they are now.
type State struct {
	Runs   []Run
	Flags  []string
	Report []Reported
}

func (s *Store) State() State {
	st := State{Runs: s.Runs()}
	rows, err := s.db.Query(`SELECT key FROM flow_flags`)
	if err != nil {
		return st
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil {
			st.Flags = append(st.Flags, k)
		}
	}
	return st
}

func (s State) Paused() bool { return slices.Contains(s.Flags, pausedKey) }

func (s State) Careful(flow, ticket string) bool {
	return slices.Contains(s.Flags, carefulKey(flow, ticket))
}
