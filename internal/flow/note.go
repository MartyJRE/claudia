package flow

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Mark is what a step's posts say about who wrote them. false turns it off.
type Mark struct {
	Off        bool
	Reviewed   string
	Unreviewed string
}

func (m *Mark) UnmarshalJSON(b []byte) error {
	var on bool
	if json.Unmarshal(b, &on) == nil {
		m.Off = !on
		return nil
	}
	var v struct {
		Reviewed   string `json:"reviewed"`
		Unreviewed string `json:"unreviewed"`
	}
	if json.Unmarshal(b, &v) != nil {
		return errors.New(`mark is true, false or {"reviewed": "…", "unreviewed": "…"}`)
	}
	m.Reviewed, m.Unreviewed = v.Reviewed, v.Unreviewed
	return nil
}

// sentence is the mark for the way the step posts, "" for none. Only what you
// approve word for word is called reviewed.
func (m Mark) sentence(posts, name string) string {
	switch {
	case m.Off || posts == Never:
		return ""
	case posts == Auto:
		return cmp.Or(m.Unreviewed, "Written by Claude, not reviewed by a person")
	}
	return strings.ReplaceAll(cmp.Or(m.Reviewed, "Written by Claude, reviewed by {name}"), "{name}", cmp.Or(name, "a person"))
}

// Note tells the step's session how to report, what it may post and how to
// sign it. name is yours; self is the claudia binary.
func Note(f Flow, i int, key, name, self string) string {
	s := f.Steps[i]
	var b strings.Builder
	fmt.Fprintf(&b, "This session is the step %q (%d of %d) of the workflow %q for %s. ", s.Name, i+1, len(f.Steps), f.Label, key)
	fmt.Fprintf(&b, "Tell claudia how it ends with exactly one of these commands, as the last thing you do: `%[1]s ctl step done \"<result in one line>\"` when the step's work is finished, "+
		"`%[1]s ctl step ask \"<the question>\"` when you need an answer or a decision from the user, or `%[1]s ctl step failed \"<why>\"` when it can't be done. ", self)
	b.WriteString("After the user answers, carry on and report again. The next step may start on its own once you report done, so never report it with work or questions left. " +
		"A question meant for anyone else goes to the user first, through `ctl step ask`. ")
	switch s.Posts {
	case Never:
		b.WriteString("Post nothing to Jira, Confluence, GitLab or Teams in this step.")
	case Auto:
		b.WriteString("You may post to Jira, Confluence, GitLab and Teams in this step when the work calls for it, without asking.")
	default:
		b.WriteString("Before anything goes to Jira, Confluence, GitLab or Teams, show the user its exact text and post only what they approve. If the text changes after that, show it again.")
	}
	if text := f.Mark.sentence(s.Posts, name); text != "" {
		q, _ := json.Marshal(text)
		fmt.Fprintf(&b, " Mark what you post with this sentence: on Jira and Confluence use ADF content and start the body with the panel node "+
			`{"type":"panel","attrs":{"panelType":"info"},"content":[{"type":"paragraph","content":[{"type":"text","text":%s}]}]}`+
			"; start GitLab comments and MR descriptions with the line `> %s`; end Teams messages with it on a line of its own. Don't put it in commits.", q, text)
	}
	return b.String()
}

// Fill is the step's prompt for a ticket; brief is where its description was
// exported.
func (s Step) Fill(key, brief string) string {
	return strings.NewReplacer("{key}", key, "{brief}", brief).Replace(s.Prompt)
}
