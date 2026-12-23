package teams

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const eventsJSON = `{"value":[
  {"id":"e2","subject":"Planning","start":{"dateTime":"2026-11-04T09:00:00.0000000","timeZone":"UTC"},"end":{"dateTime":"2026-11-04T10:00:00.0000000"},
   "organizer":{"emailAddress":{"name":"Vaclav"}},"responseStatus":{"response":"notResponded"},"webLink":"https://outlook/e2",
   "onlineMeeting":{"joinUrl":"https://teams/join"},"location":{"displayName":"Room 1"}},
  {"id":"e1","subject":"Standup","start":{"dateTime":"2026-11-03T13:00:00.0000000"},"end":{"dateTime":"2026-11-03T13:15:00.0000000"},
   "organizer":{"emailAddress":{"name":"Martin Prazak"}},"responseStatus":{"response":"organizer"}},
  {"id":"e0","subject":"Cancelled","isCancelled":true,"start":{"dateTime":"2026-11-03T14:00:00.0000000"},"end":{"dateTime":"2026-11-03T15:00:00.0000000"},
   "responseStatus":{"response":"notResponded"}},
  {"id":"s1","seriesMasterId":"S","subject":"Daily","start":{"dateTime":"2026-11-05T09:00:00.0000000"},"end":{"dateTime":"2026-11-05T09:15:00.0000000"},
   "organizer":{"emailAddress":{"name":"Vaclav"}},"responseStatus":{"response":"notResponded"}},
  {"id":"s2","seriesMasterId":"S","subject":"Daily","start":{"dateTime":"2026-11-06T09:00:00.0000000"},"end":{"dateTime":"2026-11-06T09:15:00.0000000"},
   "organizer":{"emailAddress":{"name":"Vaclav"}},"responseStatus":{"response":"notResponded"}},
  {"id":"e3","subject":"Already started","start":{"dateTime":"2026-11-03T11:00:00.0000000"},"end":{"dateTime":"2026-11-03T13:00:00.0000000"},
   "responseStatus":{"response":"notResponded"}}
]}`

func TestCalendar(t *testing.T) {
	fixedNow(t)
	evs, err := parseEvents([]byte(eventsJSON))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 5 || evs[0].ID != "e3" || evs[1].ID != "e1" || evs[2].ID != "e2" || evs[3].Series != "S" {
		t.Fatalf("by start, cancelled left out: %+v", evs)
	}
	e := evs[2]
	if e.Subject != "Planning" || !e.Start.Equal(time.Date(2026, 11, 4, 9, 0, 0, 0, time.UTC)) || e.Online != "https://teams/join" ||
		e.Organizer != "Vaclav" || e.Location != "Room 1" || e.Ref() != "event/e2" {
		t.Errorf("event: %+v", e)
	}
	inv := invites(evs)
	if len(inv) != 2 || inv[0].Ref != "event/e2" || inv[0].Kind != "invite" || inv[0].From != "Vaclav" || inv[0].Text != "Planning" {
		t.Errorf("only unanswered invites still ahead: %+v", inv)
	}
	if inv[1].Ref != "event/S" || !strings.HasSuffix(inv[1].Where, ", recurring") || !strings.HasPrefix(inv[1].Where, "from Thu 5 Nov") {
		t.Errorf("a recurring meeting is one invite, for its series: %+v", inv[1])
	}
	if _, err := parseEvents([]byte("x")); err == nil {
		t.Error("garbage")
	}

	f := &fake{t: t}
	c := newTestClient(t, f)
	c.tok = token{Access: "at", Expires: time.Now().Add(time.Hour), Scopes: allScopes}
	s, err := c.Fetch()
	if err != nil || len(s.Events) != 5 {
		t.Fatalf("fetch reads the calendar: %v %+v", err, s.Events)
	}
	if last := s.Waiting[len(s.Waiting)-1]; last.Kind != "invite" {
		t.Errorf("waiting is sorted, the invite (tomorrow) last: %+v", s.Waiting)
	}
	c2 := failingClient(t, map[string]int{"/graph/me/calendarView": 500}, "")
	if _, err := c2.Fetch(); err == nil {
		t.Error("calendar failing fails the fetch")
	}
}

// graphSrv routes path → handler; unknown paths 404 and are recorded.
type graphSrv struct {
	t      *testing.T
	routes map[string]http.HandlerFunc
	log    []string
	bodies map[string]map[string]any
	raw    map[string][]byte
}

func (g *graphSrv) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.log = append(g.log, r.Method+" "+r.URL.Path)
	b, _ := io.ReadAll(r.Body)
	var v map[string]any
	if json.Unmarshal(b, &v) == nil {
		g.bodies[r.Method+" "+r.URL.Path] = v
	} else {
		g.raw[r.Method+" "+r.URL.Path+" "+r.Header.Get("Content-Range")] = b
	}
	if h, ok := g.routes[r.Method+" "+r.URL.Path]; ok {
		h(w, r)
		return
	}
	w.WriteHeader(404)
}

func reply(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, body) }
}

func graphClient(t *testing.T, routes map[string]http.HandlerFunc) (*Client, *graphSrv) {
	g := &graphSrv{t: t, routes: routes, bodies: map[string]map[string]any{}, raw: map[string][]byte{}}
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	c.graph, c.login = srv.URL, srv.URL
	c.tok = token{Access: "at", Expires: time.Now().Add(time.Hour), Scopes: allScopes}
	c.me = me{ID: "me-id", DisplayName: "Martin Prazak"}
	return c, g
}

func TestRespond(t *testing.T) {
	c, g := graphClient(t, map[string]http.HandlerFunc{"POST /me/events/e2/tentativelyAccept": reply("")})
	if err := c.Respond("event/e2", "tentative", "running late"); err != nil {
		t.Fatal(err)
	}
	if b := g.bodies["POST /me/events/e2/tentativelyAccept"]; b["comment"] != "running late" || b["sendResponse"] != true {
		t.Errorf("body %+v", b)
	}
	for _, bad := range [][2]string{{"chat/x/1", "accept"}, {"event/", "accept"}, {"event/e2", "maybe"}, {"event/zz", "accept"}} {
		if err := c.Respond(bad[0], bad[1], ""); err == nil {
			t.Errorf("%v should fail", bad)
		}
	}
	c.graph = "http://127.0.0.1:1"
	if _, err := c.Calendar(time.Now(), time.Now()); err == nil {
		t.Error("unreachable")
	}
}

func TestPerson(t *testing.T) {
	var filters []string
	c, _ := graphClient(t, map[string]http.HandlerFunc{"GET /users": func(w http.ResponseWriter, r *http.Request) {
		f := r.URL.Query().Get("$filter")
		filters = append(filters, f)
		switch {
		case strings.Contains(f, "lukas@x.com"):
			io.WriteString(w, `{"value":[{"id":"l1","displayName":"Lukas Laczi","userPrincipalName":"lukas@x.com"}]}`)
		case strings.Contains(f, "'Lukas'"):
			io.WriteString(w, `{"value":[{"id":"l1","displayName":"Lukas Laczi","mail":"lukas@x.com"},{"id":"l2","displayName":"Lukas Flek","mail":"flek@x.com"}]}`)
		case strings.Contains(f, "'O''Brien'"):
			io.WriteString(w, `{"value":[{"id":"o","displayName":"Pat O'Brien","mail":"pat@x.com"}]}`)
		case strings.Contains(f, "'boom'"):
			w.WriteHeader(500)
		default:
			io.WriteString(w, `{"value":[]}`)
		}
	}})
	p, err := c.Person("lukas@x.com")
	if err != nil || p.ID != "l1" || p.Email != "lukas@x.com" || !strings.HasPrefix(filters[0], "mail eq") {
		t.Errorf("by email, UPN as the fallback address: %v %+v %q", err, p, filters[0])
	}
	if _, err := c.Person("Lukas"); err == nil || !strings.Contains(err.Error(), "Lukas Flek <flek@x.com>") {
		t.Errorf("ambiguous names list the candidates: %v", err)
	}
	if p, err := c.Person("O'Brien"); err != nil || p.Email != "pat@x.com" {
		t.Errorf("quotes are escaped: %v %+v", err, p)
	}
	if _, err := c.Person("nobody"); err == nil || !strings.Contains(err.Error(), "nobody called") {
		t.Errorf("no match: %v", err)
	}
	if _, err := c.Person("boom"); err == nil {
		t.Error("Graph failing")
	}
}

func TestChatAndPost(t *testing.T) {
	users := func(w http.ResponseWriter, r *http.Request) {
		id := strings.Split(r.URL.Query().Get("$filter"), "'")[1]
		if id == "ghost" {
			io.WriteString(w, `{"value":[]}`)
			return
		}
		io.WriteString(w, `{"value":[{"id":"`+id+`-id","displayName":"`+id+`"}]}`)
	}
	c, g := graphClient(t, map[string]http.HandlerFunc{
		"GET /users":                                  users,
		"POST /chats":                                 reply(`{"id":"19:new"}`),
		"POST /chats/19:new/messages":                 reply(`{"id":"m9"}`),
		"GET /me/joinedTeams":                         reply(`{"value":[{"id":"T","displayName":"Technology"}]}`),
		"GET /teams/T/channels":                       reply(`{"value":[{"id":"C","displayName":"General"},{"id":"D","displayName":"Deployment"}]}`),
		"POST /teams/T/channels/C/messages":           reply(`{"id":"p1"}`),
		"POST /teams/T/channels/C/messages/x/replies": reply(`{"id":"r1"}`),
		"POST /teams/T/channels/D/messages":           reply(`{"id":"p2"}`),
		"POST /teams/T/channels/D/messages/x/replies": reply(`{"id":"r2"}`),
		"POST /teams/T/channels/Z/messages/x/replies": reply(`{"id":"r3"}`),
	})
	ref, err := c.Chat([]string{"lukas"}, "hi\nthere")
	if err != nil || ref != "chat/19:new/m9" {
		t.Fatalf("chat: %v %q", err, ref)
	}
	chat := g.bodies["POST /chats"]
	members := chat["members"].([]any)
	if chat["chatType"] != "oneOnOne" || len(members) != 2 || members[0].(map[string]any)["user@odata.bind"] != "https://graph.microsoft.com/v1.0/users('me-id')" ||
		members[1].(map[string]any)["user@odata.bind"] != "https://graph.microsoft.com/v1.0/users('lukas-id')" {
		t.Errorf("chat body %+v", chat)
	}
	if b := g.bodies["POST /chats/19:new/messages"]["body"].(map[string]any)["content"]; b != "hi<br>there" {
		t.Errorf("message %v", b)
	}
	c.Chat([]string{"lukas", "pavel"}, "all")
	if g.bodies["POST /chats"]["chatType"] != "group" {
		t.Error("several people make a group chat")
	}
	for _, who := range [][]string{nil, {"ghost"}} {
		if _, err := c.Chat(who, "x"); err == nil {
			t.Errorf("%v should fail", who)
		}
	}

	for _, name := range []string{"technology/general", "T/C"} {
		if ref, err := c.Post(name, "news"); err != nil || ref != "T/C/p1" {
			t.Errorf("post to %s: %v %q", name, err, ref)
		}
	}
	for _, bad := range []string{"General", "Technology/Random"} {
		if _, err := c.Post(bad, "x"); err == nil {
			t.Errorf("%q should fail", bad)
		}
	}
	if err := c.Reply("T/C/x", "ok"); err != nil {
		t.Error(err)
	}

	wantMention := `[{"id":0,"mentionText":"Deployment","mentioned":{"conversation":{"conversationIdentityType":"channel","displayName":"Deployment","id":"D"}}}]`
	mentioned := func(key, wantBody string) {
		t.Helper()
		msg := g.bodies[key]
		if b := msg["body"].(map[string]any)["content"]; b != wantBody {
			t.Errorf("%s body %v", key, b)
		}
		if js, _ := json.Marshal(msg["mentions"]); string(js) != wantMention {
			t.Errorf("%s mentions %s", key, js)
		}
	}
	if _, err := c.Post("Technology/Deployment", "@deployment please deploy"); err != nil {
		t.Fatal(err)
	}
	mentioned("POST /teams/T/channels/D/messages", `<at id="0">Deployment</at> please deploy`)
	if err := c.Reply("T/D/x", "done, @Deployment"); err != nil {
		t.Fatal(err)
	}
	mentioned("POST /teams/T/channels/D/messages/x/replies", `done, <at id="0">Deployment</at>`)
	c.Post("Technology/Deployment", "no one to tag")
	if _, ok := g.bodies["POST /teams/T/channels/D/messages"]["mentions"]; ok {
		t.Error("no mention, no mentions key")
	}
	if err := c.Reply("T/Z/x", "hi @Deployment"); err == nil || !strings.Contains(err.Error(), "@mention") {
		t.Errorf("an unknown channel with an @ should fail: %v", err)
	}
	if err := c.Reply("T/Z/x", "no tags here"); err != nil {
		t.Errorf("an unknown channel without an @ sends: %v", err)
	}
	c.Chat([]string{"lukas"}, "@Deployment")
	if msg := g.bodies["POST /chats/19:new/messages"]; msg["mentions"] != nil || msg["body"].(map[string]any)["content"] != "@Deployment" {
		t.Errorf("chats get no mentions: %+v", msg)
	}

	c2, _ := graphClient(t, map[string]http.HandlerFunc{})
	if _, err := c2.Post("a/b", "x"); err == nil {
		t.Error("channels failing")
	}
	c2.me = me{}
	if _, err := c2.Chat([]string{"x"}, "x"); err == nil {
		t.Error("who am I failing")
	}
	c3, _ := graphClient(t, map[string]http.HandlerFunc{"GET /users": users})
	if _, err := c3.Chat([]string{"x"}, "x"); err == nil {
		t.Error("creating the chat failing")
	}
}

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	small := filepath.Join(dir, "notes.txt")
	os.WriteFile(small, []byte("hello"), 0o644)
	big := filepath.Join(dir, "big log.bin")
	old := uploadChunk
	uploadChunk = 2 << 20
	t.Cleanup(func() { uploadChunk = old })
	os.WriteFile(big, make([]byte, 5<<20), 0o644)

	var session string
	c, g := graphClient(t, map[string]http.HandlerFunc{
		"PUT /me/drive/root:/Microsoft Teams Chat Files/notes.txt:/content": reply(`{"eTag":"\"{6C1C6B5E-AAAA-4BBB-8CCC-000000000001},1\"","name":"notes.txt","webUrl":"https://sp/notes.txt"}`),
		"GET /teams/T/channels/C/filesFolder":                               reply(`{"id":"F","parentReference":{"driveId":"D"}}`),
		"POST /drives/D/items/F:/big log.bin:/createUploadSession": func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"uploadUrl":"`+session+`"}`)
		},
		"POST /me/drive/root:/Microsoft Teams Chat Files/big log.bin:/createUploadSession": func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"uploadUrl":"`+session+`"}`)
		},
		"PUT /upload": func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "" {
				t.Error("upload sessions must go without the token")
			}
			io.WriteString(w, `{"eTag":"\"{ABC},2\"","name":"big log.bin","webUrl":"https://sp/big"}`)
		},
		"POST /chats/19:a/messages":                                             reply(`{"id":"m1"}`),
		"POST /teams/T/channels/C/messages/r/replies":                           reply(`{"id":"r2"}`),
		"GET /shares/" + "u!aHR0cHM6Ly9zcC9ub3Rlcy50eHQ" + "/driveItem":         reply(`{"name":"notes.txt"}`),
		"GET /shares/" + "u!aHR0cHM6Ly9zcC9ub3Rlcy50eHQ" + "/driveItem/content": reply("hello"),
		"GET /shares/u!aHR0cHM6Ly9zcC9ldmls/driveItem":                          reply(`{"name":"../evil"}`),
	})
	session = c.graph + "/upload"

	if err := c.Reply("chat/19:a/m0", "see", small); err != nil {
		t.Fatal(err)
	}
	msg := g.bodies["POST /chats/19:a/messages"]
	att := msg["attachments"].([]any)[0].(map[string]any)
	if att["id"] != "6c1c6b5e-aaaa-4bbb-8ccc-000000000001" || att["contentType"] != "reference" || att["contentUrl"] != "https://sp/notes.txt" || att["name"] != "notes.txt" {
		t.Errorf("attachment %+v", att)
	}
	if b := msg["body"].(map[string]any)["content"]; b != `see<attachment id="6c1c6b5e-aaaa-4bbb-8ccc-000000000001"></attachment>` {
		t.Errorf("body %v", b)
	}

	if err := c.Reply("T/C/r", "log", big); err != nil {
		t.Fatal(err)
	}
	if len(g.raw["PUT /upload bytes 0-2097151/5242880"]) != 2<<20 || len(g.raw["PUT /upload bytes 4194304-5242879/5242880"]) != 1<<20 {
		t.Errorf("chunks: %v", keys(g.raw))
	}
	if b := g.bodies["POST /teams/T/channels/C/messages/r/replies"]["body"].(map[string]any)["content"]; b != `log<attachment id="abc"></attachment>` {
		t.Errorf("body %v", b)
	}

	if err := c.Reply("chat/19:a/m0", "x", filepath.Join(dir, "missing")); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Errorf("a missing file: %v", err)
	}
	if err := c.Reply("T/Z/r", "x", small); err == nil {
		t.Error("no files folder")
	}
	if err := c.Reply("chat/19:zz/m0", "x"); err == nil {
		t.Error("send failing")
	}
	if err := c.Reply("chat/19:a/m0", "x", filepath.Join(dir, "big log.bin")); err != nil {
		t.Error(err)
	}
	g.routes["PUT /upload"] = func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }
	if err := c.Reply("T/C/r", "x", big); err == nil {
		t.Error("chunk failing")
	}
	delete(g.routes, "POST /drives/D/items/F:/big log.bin:/createUploadSession")
	if err := c.Reply("T/C/r", "x", big); err == nil {
		t.Error("session failing")
	}
	other := filepath.Join(dir, "other.txt")
	os.WriteFile(other, []byte("x"), 0o644)
	if err := c.Reply("chat/19:a/m0", "x", other); err == nil {
		t.Error("simple upload failing")
	}

	out := t.TempDir()
	p, err := c.Download("https://sp/notes.txt", out)
	if b, _ := os.ReadFile(p); err != nil || string(b) != "hello" || filepath.Base(p) != "notes.txt" {
		t.Errorf("download: %v %q", err, p)
	}
	if _, err := c.Download("https://sp/evil", out); err == nil {
		t.Error("names that escape the folder are refused")
	}
	if _, err := c.Download("https://sp/none", out); err == nil {
		t.Error("unknown share")
	}
	g.routes["GET /shares/u!aHR0cHM6Ly9zcC9ub3Rlcy50eHQ/driveItem/content"] = func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403) }
	if _, err := c.Download("https://sp/notes.txt", out); err == nil {
		t.Error("content failing")
	}

	got := files([]attachment{{ContentType: "reference", Name: "a.pdf", ContentURL: "u"}, {ContentType: "application/vnd.microsoft.card.adaptive"}})
	if len(got) != 1 || got[0].Name != "a.pdf" {
		t.Errorf("only file references are files: %+v", got)
	}
}

func keys[V any](m map[string]V) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestReactionsAnswer(t *testing.T) {
	fixedNow(t)
	body := `{"value":[
	  {"id":"r1","createdDateTime":"2026-11-03T08:00:00Z","from":{"user":{"id":"l","displayName":"L"}},"body":{"content":"review pls"},
	   "mentions":[{"mentioned":{"user":{"id":"me"}}}],"reactions":[{"reactionType":"✅","user":{"user":{"id":"me","displayName":null}}}]},
	  {"id":"r2","createdDateTime":"2026-11-03T08:00:00Z","from":{"user":{"id":"l","displayName":"L"}},"body":{"content":"root"},
	   "reactions":[{"reactionType":"like","user":{"user":{"id":"me"}}},{"reactionType":"like","user":{"user":{"id":"me"}}},{"reactionType":"like","user":{"application":{"id":"bot"}}}],
	   "replies":[{"id":"a","createdDateTime":"2026-11-03T08:10:00Z","from":{"user":{"id":"p","displayName":"P"}},"body":{"content":"you?"},"mentions":[{"mentioned":{"user":{"id":"me"}}}]}]},
	  {"id":"r3","createdDateTime":"2026-11-03T08:00:00Z","from":{"user":{"id":"l","displayName":"L"}},"body":{"content":"someone else reacted"},
	   "mentions":[{"mentioned":{"user":{"id":"me"}}}],"reactions":[{"reactionType":"✅","user":{"user":{"id":"p"}}}]}
	]}`
	ws, err := unansweredMentions([]byte(body), Channel{TeamID: "T", ChannelID: "C"}, "me", "gitlab.example.com")
	if err != nil || len(ws) != 1 || ws[0].Ref != "T/C/r3" {
		t.Errorf("my reaction on the mention or on the thread's post answers it, someone else's doesn't: %v %+v", err, ws)
	}
	posts, _ := Parse([]byte(body), "gitlab.example.com")
	if !posts[0].Reacted("me") || posts[2].Reacted("me") || posts[0].Reacted("") || len(posts[1].ReactedBy) != 1 {
		t.Errorf("reactors, once each, bots left out: %+v", posts)
	}
	if got := posts[1].ReactionsBy("me"); !slices.Equal(got, []string{"like"}) || posts[2].ReactionsBy("me") != nil {
		t.Errorf("my reactions, once each: %v", got)
	}
}

func TestToHTML(t *testing.T) {
	for in, want := range map[string]string{
		"approved <3\nthanks":                             "approved &lt;3<br>thanks",
		"run `go test ./...` & see":                       "run <code>go test ./...</code> &amp; see",
		"fix:\n```go\nif a < b {\n\treturn\n}\n```\ndone": "fix:<br><pre><code>if a &lt; b {\n\treturn\n}</code></pre>done",
		"```\nx```":                              "<pre><code>x</code></pre>",
		"a lone ` stays":                         "a lone ` stays",
		"`a` and `b`":                            "<code>a</code> and <code>b</code>",
		"`<b>` & `\"q\"`":                        "<code>&lt;b&gt;</code> &amp; <code>&#34;q&#34;</code>",
		"use ``a`b`` here":                       "use <code>a`b</code> here",
		"one line ```x := 1``` too":              "one line <code>x := 1</code> too",
		"no `split\nlines`":                      "no `split<br>lines`",
		"```\nuse `x` and <y>\n```":              "<pre><code>use `x` and &lt;y&gt;</code></pre>",
		"```\na\n```\n```sh\nb\n```":             "<pre><code>a</code></pre><pre><code>b</code></pre>",
		"```\n```":                               "<pre><code></code></pre>",
		"```\nnever closed `x`":                  "```<br>never closed <code>x</code>",
		"fix:\r\n```go\r\nx := 1\r\n```\r\ndone": "fix:<br><pre><code>x := 1</code></pre>done",
		"":                                       "",
	} {
		if got := toHTML(in, nil); got != want {
			t.Errorf("toHTML(%q) = %q, want %q", in, got, want)
		}
		if got := toHTML(in, &mentioner{name: "Deployment", id: "C"}); got != want {
			t.Errorf("without a mention, toHTML(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLinks(t *testing.T) {
	a := func(u, text string) string { return `<a href="` + u + `">` + text + `</a>` }
	bare := func(u string) string { return a(u, u) }
	for in, want := range map[string]string{
		"https://x.io/a": bare("https://x.io/a"),
		"done: https://x.io/-/merge_requests/217, please": "done: " + bare("https://x.io/-/merge_requests/217") + ", please",
		"see https://x.io/a.\nhttp://y.io":                "see " + bare("https://x.io/a") + ".<br>" + bare("http://y.io"),
		"(https://x.io/a)":                                "(" + bare("https://x.io/a") + ")",
		"https://x.io/a_(b)":                              bare("https://x.io/a_(b)"),
		"https://x.io/?a=1&b='2'#c":                       bare("https://x.io/?a=1&amp;b=&#39;2&#39;#c"),
		"<https://x.io>":                                  "&lt;" + bare("https://x.io") + "&gt;",
		"[!217](https://x.io/217) & more":                 a("https://x.io/217", "!217") + " &amp; more",
		"[a <b>](https://x.io/a_(b)).":                    a("https://x.io/a_(b)", "a &lt;b&gt;") + ".",
		"[x](javascript:alert(1))":                        "[x](javascript:alert(1))",
		"`https://x.io`":                                  "<code>https://x.io</code>",
		"```\nhttps://x.io\n```":                          "<pre><code>https://x.io</code></pre>",
		"https:// alone":                                  "https:// alone",
	} {
		if got := toHTML(in, nil); got != want {
			t.Errorf("toHTML(%q) = %q, want %q", in, got, want)
		}
	}
	m := &mentioner{name: "Deployment", id: "C"}
	if got := toHTML("@Deployment https://x.io/@Deployment", m); len(m.mentions) != 1 || !strings.HasSuffix(got, bare("https://x.io/@Deployment")) {
		t.Errorf("a mention inside a link: %q", got)
	}
}

func TestChannelMentions(t *testing.T) {
	at := func(id int, name string) string { return fmt.Sprintf(`<at id="%d">%s</at>`, id, name) }
	for _, c := range []struct {
		channel, in, want string
		n                 int
	}{
		{"Deployment", "@Deployment please deploy", at(0, "Deployment") + " please deploy", 1},
		{"Deployment", "hey @deployment.", "hey " + at(0, "Deployment") + ".", 1},
		{"Deployment", "(@DEPLOYMENT), thanks", "(" + at(0, "Deployment") + "), thanks", 1},
		{"Code Review Requests", "@code review requests: MR !1", at(0, "Code Review Requests") + ": MR !1", 1},
		{"Code Review Requests", "@Code Review", "@Code Review", 0},
		{"Deployment", "@Deployments and @Deployment_x", "@Deployments and @Deployment_x", 0},
		{"Deployment", "mail ops@deployment.com or a@Deployment or @deployment.com", "mail ops@deployment.com or a@Deployment or @deployment.com", 0},
		{"Deployment", "run `@Deployment` now", "run <code>@Deployment</code> now", 0},
		{"Deployment", "```\n@Deployment\n```\n@Deployment", "<pre><code>@Deployment</code></pre>" + at(0, "Deployment"), 1},
		{"Deployment", "@Deployment and again @Deployment", at(0, "Deployment") + " and again " + at(1, "Deployment"), 2},
		{"Deployment", "@Lukas and @Deployment", "@Lukas and " + at(0, "Deployment"), 1},
		{"R&D", "@r&d <3", at(0, "R&amp;D") + " &lt;3", 1},
		{"Deployment", "plain text", "plain text", 0},
	} {
		m := &mentioner{name: c.channel, id: "C"}
		if got := toHTML(c.in, m); got != c.want || len(m.mentions) != c.n {
			t.Errorf("%q in %s: %q with %d mentions, want %q with %d", c.in, c.channel, got, len(m.mentions), c.want, c.n)
		}
		for i, e := range m.mentions {
			conv := e["mentioned"].(map[string]any)["conversation"].(map[string]any)
			if e["id"] != i || e["mentionText"] != c.channel || conv["id"] != "C" || conv["displayName"] != c.channel || conv["conversationIdentityType"] != "channel" {
				t.Errorf("mention %d: %+v", i, e)
			}
		}
	}
}

func TestInlineImages(t *testing.T) {
	dir := t.TempDir()
	png := filepath.Join(dir, "flow.png")
	os.WriteFile(png, []byte("PNG"), 0o644)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644)
	c, g := graphClient(t, map[string]http.HandlerFunc{"POST /chats/19:a/messages": reply(`{"id":"m1"}`)})
	if err := c.Reply("chat/19:a/m0", "see", Image(png), Image(png)); err != nil {
		t.Fatal(err)
	}
	msg := g.bodies["POST /chats/19:a/messages"]
	if b := msg["body"].(map[string]any)["content"]; b != `see<br><img src="../hostedContents/1/$value" alt="flow.png"><br><img src="../hostedContents/2/$value" alt="flow.png">` {
		t.Errorf("body %v", b)
	}
	hc := msg["hostedContents"].([]any)
	if len(hc) != 2 || hc[1].(map[string]any)["@microsoft.graph.temporaryId"] != "2" || hc[0].(map[string]any)["contentBytes"] != "UE5H" ||
		hc[0].(map[string]any)["contentType"] != "image/png" || msg["attachments"] != nil {
		t.Errorf("images ride inside the message, nothing is uploaded: %+v", msg)
	}
	if err := c.Reply("chat/19:a/m0", "x", Image(filepath.Join(dir, "notes.txt"))); err == nil || !strings.Contains(err.Error(), "PNG, JPEG or GIF") {
		t.Errorf("not an image: %v", err)
	}
	if err := c.Reply("chat/19:a/m0", "x", Image(filepath.Join(dir, "gone.png"))); err == nil || !strings.Contains(err.Error(), "gone.png") {
		t.Errorf("a missing image fails: %v", err)
	}
	if err := c.Reply("chat/19:a/m0", "x", Image(dir)); err == nil {
		t.Error("an unreadable image fails")
	}
	if len(g.log) != 1 {
		t.Errorf("a failing image sends nothing: %v", g.log)
	}
}

func TestImageTypes(t *testing.T) {
	dir := t.TempDir()
	c, g := graphClient(t, map[string]http.HandlerFunc{"POST /chats/19:a/messages": reply(`{"id":"m1"}`)})
	for name, want := range map[string]string{"a.png": "image/png", "b.JPG": "image/jpeg", "c.jpeg": "image/jpeg", "d.Gif": "image/gif", "e.webp": "", "noext": ""} {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte("x"), 0o644)
		err := c.Reply("chat/19:a/m0", "", Image(p))
		if want == "" {
			if err == nil || err.Error() != name+": --image takes PNG, JPEG or GIF" {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		hc := g.bodies["POST /chats/19:a/messages"]["hostedContents"].([]any)
		if err != nil || hc[0].(map[string]any)["contentType"] != want {
			t.Errorf("%s: %v %v", name, err, hc)
		}
	}
}

func TestImagesWithFiles(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, `a "b" & c.png`)
	doc := filepath.Join(dir, "notes.txt")
	os.WriteFile(img, []byte("PNG"), 0o644)
	os.WriteFile(doc, []byte("hello"), 0o644)
	c, g := graphClient(t, map[string]http.HandlerFunc{
		"PUT /me/drive/root:/Microsoft Teams Chat Files/notes.txt:/content": reply(`{"eTag":"\"{ABC},1\"","name":"notes.txt","webUrl":"https://sp/notes.txt"}`),
		"POST /chats/19:a/messages":                                         reply(`{"id":"m1"}`),
	})
	if err := c.Reply("chat/19:a/m0", "see `x`", doc, Image(img)); err != nil {
		t.Fatal(err)
	}
	msg := g.bodies["POST /chats/19:a/messages"]
	if b := msg["body"].(map[string]any)["content"]; b != `see <code>x</code><br><img src="../hostedContents/1/$value" alt="a &#34;b&#34; &amp; c.png"><attachment id="abc"></attachment>` {
		t.Errorf("text, then images, then files: %v", b)
	}
	if len(msg["hostedContents"].([]any)) != 1 || len(msg["attachments"].([]any)) != 1 {
		t.Errorf("one of each: %+v", msg)
	}

	c.tok.Scopes = graphURL + "Chat.ReadWrite"
	g.log = nil
	err := c.Reply("chat/19:a/m0", "x", Image(img), doc)
	if !errors.Is(err, ErrNotGranted) || !strings.HasPrefix(err.Error(), "--file: ") || !strings.Contains(err.Error(), "Files.ReadWrite.All") || !strings.HasSuffix(err.Error(), "; --image works without it") {
		t.Errorf("files without their permission: %v", err)
	}
	if len(g.log) != 0 {
		t.Errorf("nothing is uploaded or sent: %v", g.log)
	}
	if err := c.Reply("chat/19:a/m0", "x", Image(img)); err != nil {
		t.Errorf("images need no file permission: %v", err)
	}
}

func TestMeID(t *testing.T) {
	c, _ := graphClient(t, nil)
	if id, err := c.MeID(); err != nil || id != "me-id" {
		t.Errorf("%q %v", id, err)
	}
}
