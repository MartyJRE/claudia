package atlassian

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"time"
)

type Issue struct {
	Key      string `json:"key"`
	Summary  string `json:"summary"`
	Status   string `json:"status"`
	Category string `json:"category"` // new | indeterminate | done
	Type     string `json:"type"`
	Priority string `json:"priority"`
	Assignee string `json:"assignee"`
	// AssigneeID tells two people of one name apart.
	AssigneeID string `json:"assignee_id,omitempty"`
	Parent     string `json:"parent"`
	// The parent's own fields, so an epic that isn't in the list can still head
	// its children in the tree.
	ParentSummary  string    `json:"parent_summary,omitempty"`
	ParentType     string    `json:"parent_type,omitempty"`
	ParentStatus   string    `json:"parent_status,omitempty"`
	ParentCategory string    `json:"parent_category,omitempty"`
	Level          int       `json:"level"` // 1 epic, 0 story/task, -1 subtask
	Sprint         *Sprint   `json:"sprint,omitempty"`
	Mine           bool      `json:"mine"`
	Updated        time.Time `json:"updated"`
	Labels         []string  `json:"labels,omitempty"`
}

type JiraSnapshot struct {
	Sprint   []Issue   `json:"sprint"`
	Team     []Issue   `json:"team"`
	Mentions []Mention `json:"mentions"`
	MyID     string    `json:"my_id,omitempty"`
	MyName   string    `json:"my_name,omitempty"`
	// Queues are the tickets waiting for each workflow, in the query's order,
	// and Flow those on their way through one.
	Queues    map[string][]Issue `json:"queues,omitempty"`
	QueueErrs map[string]string  `json:"queue_errs,omitempty"`
	Flow      []Issue            `json:"flow,omitempty"`
	FetchedAt time.Time          `json:"fetched_at"`
}

type Sprint struct {
	ID    int       `json:"id"`
	Name  string    `json:"name"`
	State string    `json:"state"` // active, future, closed
	Start time.Time `json:"startDate"`
}

// currentSprint picks the sprint an issue belongs to now: the active one, else
// the next future one, else the last closed one.
func currentSprint(ss []Sprint) *Sprint {
	rank := map[string]int{"active": 0, "future": 1, "closed": 2}
	var best *Sprint
	for i := range ss {
		s := &ss[i]
		switch {
		case best == nil, rank[s.State] < rank[best.State]:
			best = s
		case rank[s.State] == rank[best.State]:
			if (s.State == "closed" && s.ID > best.ID) || (s.State != "closed" && s.ID < best.ID) {
				best = s
			}
		}
	}
	return best
}

type rawIssue struct {
	Key    string `json:"key"`
	Fields struct {
		Summary string `json:"summary"`
		Status  struct {
			Name     string `json:"name"`
			Category struct {
				Key string `json:"key"`
			} `json:"statusCategory"`
		} `json:"status"`
		IssueType struct {
			Name  string `json:"name"`
			Level int    `json:"hierarchyLevel"`
		} `json:"issuetype"`
		Priority struct {
			Name string `json:"name"`
		} `json:"priority"`
		Assignee *struct {
			AccountID   string `json:"accountId"`
			DisplayName string `json:"displayName"`
		} `json:"assignee"`
		Parent *struct {
			Key    string `json:"key"`
			Fields struct {
				Summary string `json:"summary"`
				Status  struct {
					Name     string `json:"name"`
					Category struct {
						Key string `json:"key"`
					} `json:"statusCategory"`
				} `json:"status"`
				IssueType struct {
					Name string `json:"name"`
				} `json:"issuetype"`
			} `json:"fields"`
		} `json:"parent"`
		Updated string   `json:"updated"`
		Labels  []string `json:"labels"`
	} `json:"fields"`
	Raw map[string]json.RawMessage `json:"-"`
}

func (r *rawIssue) UnmarshalJSON(b []byte) error {
	type plain rawIssue
	if err := json.Unmarshal(b, (*plain)(r)); err != nil {
		return err
	}
	var outer struct {
		Fields map[string]json.RawMessage `json:"fields"`
	}
	_ = json.Unmarshal(b, &outer)
	r.Raw = outer.Fields
	return nil
}

// sprintField finds the site's sprint custom field once.
func (c *Client) sprintField() string {
	c.sprintOnce.Do(func() {
		var fields []struct {
			ID     string `json:"id"`
			Schema struct {
				Custom string `json:"custom"`
			} `json:"schema"`
		}
		if c.do("GET", "/rest/api/3/field", nil, nil, &fields) != nil {
			return
		}
		for _, f := range fields {
			if f.Schema.Custom == "com.pyxis.greenhopper.jira:gh-sprint" {
				c.sprintID = f.ID
				return
			}
		}
	})
	return c.sprintID
}

func (r rawIssue) issue(sf, me string) Issue {
	i := Issue{
		Key:      r.Key,
		Summary:  r.Fields.Summary,
		Status:   r.Fields.Status.Name,
		Category: r.Fields.Status.Category.Key,
		Type:     r.Fields.IssueType.Name,
		Priority: r.Fields.Priority.Name,
		Level:    r.Fields.IssueType.Level,
		Labels:   r.Fields.Labels,
	}
	if raw, ok := r.Raw[sf]; ok && sf != "" {
		var ss []Sprint
		if json.Unmarshal(raw, &ss) == nil {
			i.Sprint = currentSprint(ss)
		}
	}
	if a := r.Fields.Assignee; a != nil {
		i.Assignee, i.AssigneeID = a.DisplayName, a.AccountID
		i.Mine = a.AccountID == me
	}
	if p := r.Fields.Parent; p != nil {
		i.Parent = p.Key
		i.ParentSummary = p.Fields.Summary
		i.ParentType = p.Fields.IssueType.Name
		i.ParentStatus = p.Fields.Status.Name
		i.ParentCategory = p.Fields.Status.Category.Key
	}
	i.Updated, _ = time.Parse("2006-01-02T15:04:05.000-0700", r.Fields.Updated)
	return i
}

func (c *Client) search(jql string, me string) ([]Issue, error) {
	var out []Issue
	next := ""
	sf := c.sprintField()
	for {
		q := url.Values{
			"jql":        {jql},
			"fields":     {strings.TrimSuffix("summary,status,issuetype,priority,assignee,parent,updated,labels,"+sf, ",")},
			"maxResults": {"100"},
		}
		if next != "" {
			q.Set("nextPageToken", next)
		}
		var res struct {
			Issues        []rawIssue `json:"issues"`
			NextPageToken string     `json:"nextPageToken"`
		}
		if err := c.do("GET", "/rest/api/3/search/jql", q, nil, &res); err != nil {
			return nil, err
		}
		for _, r := range res.Issues {
			out = append(out, r.issue(sf, me))
		}
		if res.NextPageToken == "" || len(out) >= 300 {
			return out, nil
		}
		next = res.NextPageToken
	}
}

const bulkLimit = 100 // what Jira takes in one bulkfetch

// Issues reads the issues with these keys. Keys Jira doesn't know, or you can't
// see, are left out, where a "key in (…)" search would fail as a whole.
func (c *Client) Issues(keys []string) ([]Issue, error) {
	var out []Issue
	for part := range slices.Chunk(keys, bulkLimit) {
		var res struct {
			Issues []rawIssue `json:"issues"`
		}
		body := map[string]any{"issueIdsOrKeys": part, "fields": []string{"summary", "status", "issuetype", "parent", "assignee", "labels"}}
		if err := c.do("POST", "/rest/api/3/issue/bulkfetch", nil, body, &res); err != nil {
			return nil, err
		}
		for _, r := range res.Issues {
			out = append(out, r.issue("", ""))
		}
	}
	return out, nil
}

func (c *Client) Me() (string, error) {
	id, _, err := c.myself()
	return id, err
}

func (c *Client) myself() (id, name string, err error) {
	var me struct {
		AccountID   string `json:"accountId"`
		DisplayName string `json:"displayName"`
	}
	err = c.do("GET", "/rest/api/3/myself", nil, nil, &me)
	return me.AccountID, me.DisplayName, err
}

func (c *Client) FetchJira() (JiraSnapshot, error) {
	var s JiraSnapshot
	me, name, err := c.myself()
	if err != nil {
		return s, err
	}
	s.MyID, s.MyName = me, name
	s.Sprint, err = c.search("assignee = currentUser() AND (sprint in openSprints() OR sprint in futureSprints() OR statusCategory = indeterminate) ORDER BY Rank", me)
	if err != nil {
		return s, err
	}
	if p := siteConfig().JiraProject; p != "" {
		s.Team, err = c.search("project = "+p+" AND sprint in openSprints() ORDER BY Rank", me)
		if err != nil {
			return s, err
		}
	}
	if s.Mentions, err = c.Mentions(me); err != nil {
		return s, err
	}
	s.FetchedAt = time.Now()
	return s, nil
}

// AddFlows reads what the workflows need: queues by workflow, as JQL, and the
// tickets with these keys. A query with a mistake only leaves its queue empty.
func (c *Client) AddFlows(s *JiraSnapshot, queues map[string]string, keys []string) error {
	s.Queues, s.QueueErrs = map[string][]Issue{}, map[string]string{}
	for id, jql := range queues {
		is, err := c.search(jql, s.MyID)
		if err != nil {
			s.QueueErrs[id] = err.Error()
			continue
		}
		s.Queues[id] = is
	}
	var err error
	s.Flow, err = c.Issues(keys)
	for i := range s.Flow {
		s.Flow[i].Mine = s.MyID != "" && s.Flow[i].AssigneeID == s.MyID
	}
	return err
}

// Known is every issue of the snapshot by key, those in your sprint last so
// that they win.
func (s JiraSnapshot) Known() map[string]Issue {
	out := map[string]Issue{}
	add := func(is []Issue) {
		for _, i := range is {
			out[i.Key] = i
		}
	}
	for _, q := range s.Queues {
		add(q)
	}
	add(s.Flow)
	add(s.Team)
	add(s.Sprint)
	return out
}

type Transition struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	To   string `json:"to"`
}

func (c *Client) Transitions(key string) ([]Transition, error) {
	var res struct {
		Transitions []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			To   struct {
				Name string `json:"name"`
			} `json:"to"`
		} `json:"transitions"`
	}
	if err := c.do("GET", "/rest/api/3/issue/"+key+"/transitions", nil, nil, &res); err != nil {
		return nil, err
	}
	var out []Transition
	for _, t := range res.Transitions {
		out = append(out, Transition{t.ID, t.Name, t.To.Name})
	}
	return out, nil
}

func (c *Client) Transition(key, id string) error {
	body := map[string]any{"transition": map[string]string{"id": id}}
	return c.do("POST", "/rest/api/3/issue/"+key+"/transitions", nil, body, nil)
}

func (c *Client) IssueURL(key string) string { return c.Base + "/browse/" + key }

type fullIssue struct {
	Key    string `json:"key"`
	Fields struct {
		Summary     string          `json:"summary"`
		Description json.RawMessage `json:"description"`
		Status      struct {
			Name string `json:"name"`
		} `json:"status"`
		IssueType struct {
			Name string `json:"name"`
		} `json:"issuetype"`
		Parent *struct {
			Key    string `json:"key"`
			Fields struct {
				Summary string `json:"summary"`
			} `json:"fields"`
		} `json:"parent"`
		IssueLinks []struct {
			Type struct {
				Inward  string `json:"inward"`
				Outward string `json:"outward"`
			} `json:"type"`
			InwardIssue  *linked `json:"inwardIssue"`
			OutwardIssue *linked `json:"outwardIssue"`
		} `json:"issuelinks"`
		Attachment []struct {
			Filename string `json:"filename"`
			MimeType string `json:"mimeType"`
			Size     int64  `json:"size"`
			Content  string `json:"content"`
		} `json:"attachment"`
		Comment struct {
			Comments []struct {
				Author struct {
					DisplayName string `json:"displayName"`
				} `json:"author"`
				Created string          `json:"created"`
				Body    json.RawMessage `json:"body"`
			} `json:"comments"`
		} `json:"comment"`
	} `json:"fields"`
}

type linked struct {
	Key    string `json:"key"`
	Fields struct {
		Summary string `json:"summary"`
		Status  struct {
			Name string `json:"name"`
		} `json:"status"`
	} `json:"fields"`
}

func trimDate(s string) string {
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}
