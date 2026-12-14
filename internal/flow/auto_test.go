package flow

import (
	"strings"
	"testing"
	"time"
)

func TestMay(t *testing.T) {
	setup(t, map[string]string{"hot.json": hotTub, "own.json": strings.Replace(strings.Replace(hotTub, `"label": "Hot tub"`, `"label": "Own", "queue": "q", "max_running": 2`, 1), `{"name": "analyse",`, `{"name": "analyse", "start": "auto",`, 1)})
	s := open(t)
	hot, _ := Get("hot")
	own, _ := Get("own")
	tk := Ticket{Key: "ABC-1", Known: true}
	room := Room{Usage: 10}
	may := func(f Flow, t2 Ticket, queued bool, room Room, want string) Decision {
		t.Helper()
		d := s.State().May(f, t2, queued, room)
		if d.OK != (want == "") || want != "" && !strings.Contains(d.Why, want) {
			t.Errorf("%+v, want %q", d, want)
		}
		return d
	}
	may(hot, tk, true, room, "not an automatic step")
	may(own, tk, false, room, "you start the first step")
	if d := may(own, tk, true, room, ""); d.Step != 0 || d.Round != 1 {
		t.Errorf("%+v", d)
	}
	may(own, tk, true, Room{Usage: 10, UnderWay: 2}, "2 under way")
	may(own, Ticket{Key: "ABC-1", Known: true, Closed: true}, true, room, "closed")
	_ = s.SetCareful("own", "ABC-1", true)
	may(own, tk, true, room, "you start the first step")

	run := func(step, state string) {
		t.Helper()
		time.Sleep(2 * time.Millisecond)
		r, err := s.Start(Run{Ticket: "ABC-1", Flow: "hot", Step: step})
		if err != nil {
			t.Fatal(err)
		}
		_ = s.Set(r.ID, state, "x")
	}
	run("analyse", Done)
	may(hot, tk, false, room, "not an automatic step") // it asks first
	for _, st := range []string{Running, Waiting, Failed} {
		run("implement", st)
		may(hot, tk, false, room, "not an automatic step")
	}
	run("implement", Done)
	if d := may(hot, tk, false, room, ""); d.Step != 3 || d.Round != 1 {
		t.Errorf("past the step when skips: %+v", d)
	}
	if d := may(hot, Ticket{Key: "ABC-1", Labels: []string{"db"}, Known: true}, false, room, ""); d.Step != 2 {
		t.Errorf("%+v", d)
	}
	may(hot, tk, false, Room{Usage: 10, Running: 1}, "1 running")
	may(hot, tk, false, Room{Usage: 10, UnderWay: 5}, "") // it's one of them
	may(hot, tk, false, Room{Usage: 80}, "plan usage is 80%")
	may(hot, tk, false, Room{Usage: -1}, "isn't known")
	free := hot
	n := 100
	free.MaxUsage = &n
	may(free, tk, false, Room{Usage: -1}, "")
	_ = s.SetPaused(true)
	may(hot, tk, false, room, "paused")
	_ = s.SetPaused(false)
	_ = s.SetCareful("hot", "ABC-1", true)
	may(hot, tk, false, room, "not an automatic step")
	_ = s.SetCareful("hot", "ABC-1", false)
	run("test plan", Done)
	may(hot, tk, false, room, "nothing left")
	run("analyse", Done)
	run("implement", Done)
	if d := may(hot, tk, false, room, ""); d.Round != 2 {
		t.Errorf("another time round claims another round: %+v", d)
	}
}

func TestLoadAndWanted(t *testing.T) {
	setup(t, map[string]string{"hot.json": hotTub})
	s, f := open(t), All()[0]
	f.Queue = "labels = hot-tub"
	for key, st := range map[string]string{"ABC-1": Running, "ABC-2": Waiting, "ABC-3": Failed, "ABC-4": Running} {
		r, _ := s.Start(Run{Ticket: key, Flow: "hot", Step: "analyse"})
		_ = s.Set(r.ID, st, "")
	}
	_, _ = s.Start(Run{Ticket: "ABC-9", Flow: "gone", Step: "x"})
	st := s.State()
	running, underWay := st.Load(f, func(k string) Ticket { return Ticket{Key: k, Known: true, Closed: k == "ABC-4"} })
	if running != 1 || underWay != 3 {
		t.Errorf("%d running, %d under way", running, underWay)
	}
	st.Report = []Reported{{Flow: "hot", Ticket: "ABC-5", Since: time.Now()}, {Flow: "hot", Ticket: "ABC-6", Since: time.Now().AddDate(0, -2, 0)}}
	q, keys := st.Wanted([]Flow{f})
	if q["hot"] != "labels = hot-tub" || len(keys) != 5 {
		t.Errorf("%v %v: not those of a workflow that's gone, nor old ones", q, keys)
	}
}
