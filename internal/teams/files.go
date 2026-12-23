package teams

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// File is a file attached to a message: a link into SharePoint or OneDrive.
type File struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type driveItem struct {
	ETag   string `json:"eTag"`
	Name   string `json:"name"`
	WebURL string `json:"webUrl"`
}

// attachmentID is the GUID Teams expects as a reference attachment's id: the
// one in the drive item's eTag, "{GUID},n".
func (d driveItem) attachmentID() string {
	id, _, _ := strings.Cut(strings.Trim(d.ETag, `"{`), "}")
	return strings.ToLower(id)
}

// uploadChunk is a multiple of 320 KiB, as upload sessions require.
var uploadChunk = 320 * 1024 * 32

// upload puts a local file under prefix (a drive path ending where the file
// name goes) and returns the new item. Files up to 4 MB go in one request,
// bigger ones through an upload session.
func (c *Client) upload(prefix, local string) (driveItem, error) {
	b, err := os.ReadFile(local)
	if err != nil {
		return driveItem{}, err
	}
	name := filepath.Base(local)
	target := prefix + url.PathEscape(name) + ":"
	var it driveItem
	if len(b) <= 4<<20 {
		out, err := c.send("PUT", c.graph+target+"/content", bytes.NewReader(b), map[string]string{"Content-Type": "application/octet-stream"}, true)
		if err != nil {
			return driveItem{}, err
		}
		return it, json.Unmarshal(out, &it)
	}
	var sess struct {
		UploadURL string `json:"uploadUrl"`
	}
	if err := c.getJSONPost(target+"/createUploadSession", map[string]any{"item": map[string]string{"@microsoft.graph.conflictBehavior": "rename"}}, &sess); err != nil {
		return driveItem{}, err
	}
	var out []byte
	for off := 0; off < len(b); off += uploadChunk {
		end := min(off+uploadChunk, len(b))
		out, err = c.send("PUT", sess.UploadURL, bytes.NewReader(b[off:end]), map[string]string{
			"Content-Range": fmt.Sprintf("bytes %d-%d/%d", off, end-1, len(b)),
		}, false)
		if err != nil {
			return driveItem{}, err
		}
	}
	return it, json.Unmarshal(out, &it)
}

func (c *Client) getJSONPost(path string, body, v any) error {
	b, err := c.do("POST", path, body)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// folderFor is the upload prefix for a file sent to r: your OneDrive's Teams
// chat files folder for a chat, the channel's own files folder for a channel.
func (c *Client) folderFor(r ref) (string, error) {
	if r.chat != "" {
		return "/me/drive/root:/Microsoft%20Teams%20Chat%20Files/", nil
	}
	var f struct {
		ID     string `json:"id"`
		Parent struct {
			DriveID string `json:"driveId"`
		} `json:"parentReference"`
	}
	if err := c.getJSON("/teams/"+url.PathEscape(r.team)+"/channels/"+url.PathEscape(r.channel)+"/filesFolder", &f); err != nil {
		return "", err
	}
	return "/drives/" + url.PathEscape(f.Parent.DriveID) + "/items/" + url.PathEscape(f.ID) + ":/", nil
}

var (
	fenceRe  = regexp.MustCompile("(?s)```[^\n`]*\n(.*?)\n?```")
	inlineRe = regexp.MustCompile("```[^\n]+?```|``[^\n]+?``|`[^`\n]+`" +
		`|\[([^\[\]\n]+)\]\((https?://(?:[^\s()<>"]|\([^\s()<>"]*\))+)\)` +
		"|\\bhttps?://[^\\s<>\"`]+")
)

// toHTML escapes plain text for a message body, turning Markdown code
// (```fenced``` and `inline`) into Teams' code formatting, and URLs and
// [text](url) into links, as Teams doesn't link a URL sent through Graph.
func toHTML(text string, m *mentioner) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var b strings.Builder
	for {
		loc := fenceRe.FindStringSubmatchIndex(text)
		if loc == nil {
			break
		}
		b.WriteString(prose(text[:loc[0]], m))
		b.WriteString("<pre><code>" + html.EscapeString(text[loc[2]:loc[3]]) + "</code></pre>")
		text = strings.TrimPrefix(text[loc[1]:], "\n")
	}
	b.WriteString(prose(text, m))
	return b.String()
}

func prose(s string, m *mentioner) string {
	var b strings.Builder
	last := 0
	for _, loc := range inlineRe.FindAllStringSubmatchIndex(s, -1) {
		b.WriteString(m.apply(html.EscapeString(s[last:loc[0]])))
		c := s[loc[0]:loc[1]]
		last = loc[1]
		switch {
		case c[0] == '`':
			n := len(c) - len(strings.TrimLeft(c, "`"))
			b.WriteString("<code>" + html.EscapeString(c[n:len(c)-n]) + "</code>")
		case loc[2] >= 0:
			b.WriteString(link(s[loc[4]:loc[5]], s[loc[2]:loc[3]]))
		default:
			u := trimURL(c)
			b.WriteString(link(u, u))
			last = loc[0] + len(u)
		}
	}
	b.WriteString(m.apply(html.EscapeString(s[last:])))
	return strings.ReplaceAll(b.String(), "\n", "<br>")
}

func link(u, text string) string {
	return `<a href="` + html.EscapeString(u) + `">` + html.EscapeString(text) + "</a>"
}

// trimURL drops the sentence's punctuation from the end of a URL, and a closing
// bracket the URL didn't open.
func trimURL(u string) string {
	for {
		t := strings.TrimRight(u, ".,;:!?'*")
		if strings.HasSuffix(t, ")") && strings.Count(t, ")") > strings.Count(t, "(") ||
			strings.HasSuffix(t, "]") && strings.Count(t, "]") > strings.Count(t, "[") {
			t = t[:len(t)-1]
		}
		if t == u {
			return u
		}
		u = t
	}
}

// mentioner turns "@<channel name>" in escaped prose into channel @mentions.
type mentioner struct {
	name, id string
	mentions []map[string]any
}

func (m *mentioner) apply(s string) string {
	if m == nil || m.name == "" {
		return s
	}
	needle := strings.ToLower("@" + html.EscapeString(m.name))
	// ToLower can change byte lengths outside ASCII, so match rune by rune.
	var b strings.Builder
	i := 0
	for i < len(s) {
		n := prefixFold(s[i:], needle)
		if n == 0 || !mentionStart(s[:i]) || !mentionEnd(s[i+n:]) {
			_, w := utf8.DecodeRuneInString(s[i:])
			b.WriteString(s[i : i+w])
			i += w
			continue
		}
		id := len(m.mentions)
		b.WriteString(fmt.Sprintf(`<at id="%d">%s</at>`, id, html.EscapeString(m.name)))
		m.mentions = append(m.mentions, map[string]any{
			"id":          id,
			"mentionText": m.name,
			"mentioned": map[string]any{"conversation": map[string]any{
				"id":                       m.id,
				"displayName":              m.name,
				"conversationIdentityType": "channel",
			}},
		})
		i += n
	}
	return b.String()
}

// prefixFold is how many bytes of s match lower-case needle, ignoring case, or 0.
func prefixFold(s, needle string) int {
	i := 0
	for _, want := range needle {
		if i >= len(s) {
			return 0
		}
		r, w := utf8.DecodeRuneInString(s[i:])
		if unicode.ToLower(r) != want {
			return 0
		}
		i += w
	}
	return i
}

func wordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }

// mentionStart: not glued to a word or an email's local part.
func mentionStart(before string) bool {
	r, _ := utf8.DecodeLastRuneInString(before)
	return before == "" || !wordRune(r) && !strings.ContainsRune(".-+", r)
}

// mentionEnd: not a longer word, nor a domain like "@deployment.com".
func mentionEnd(after string) bool {
	if after == "" {
		return true
	}
	r, w := utf8.DecodeRuneInString(after)
	if wordRune(r) {
		return false
	}
	if r == '.' || r == '-' {
		next, _ := utf8.DecodeRuneInString(after[w:])
		return !wordRune(next)
	}
	return true
}

// imagePrefix marks a path passed with Image: it goes inline in the message
// rather than as an uploaded file.
const imagePrefix = "\x00image:"

// Image marks a file to send inline, shown in the message itself. It needs no
// file permission: the image travels inside the message.
func Image(path string) string { return imagePrefix + path }

var imageTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif"}

// message builds a chatMessage body: the text, each image inline as hosted
// content, then each file as a reference attachment.
func (c *Client) message(r ref, text string, files []string) (map[string]any, error) {
	var m *mentioner
	if r.chat == "" && r.channelName != "" {
		m = &mentioner{name: r.channelName, id: r.channel}
	}
	content := toHTML(text, m)
	msg := map[string]any{}
	if m != nil && len(m.mentions) > 0 {
		msg["mentions"] = m.mentions
	}
	var uploads []string
	var hosted []map[string]string
	for _, f := range files {
		p, ok := strings.CutPrefix(f, imagePrefix)
		if !ok {
			uploads = append(uploads, f)
			continue
		}
		ct, ok := imageTypes[strings.ToLower(filepath.Ext(p))]
		if !ok {
			return nil, fmt.Errorf("%s: --image takes PNG, JPEG or GIF", filepath.Base(p))
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		id := fmt.Sprint(len(hosted) + 1)
		hosted = append(hosted, map[string]string{"@microsoft.graph.temporaryId": id, "contentBytes": base64.StdEncoding.EncodeToString(b), "contentType": ct})
		content += `<br><img src="../hostedContents/` + id + `/$value" alt="` + html.EscapeString(filepath.Base(p)) + `">`
	}
	if len(hosted) > 0 {
		msg["hostedContents"] = hosted
	}
	if len(uploads) > 0 {
		if err := c.need("Files.ReadWrite.All"); err != nil {
			return nil, fmt.Errorf("--file: %w; --image works without it", err)
		}
		folder, err := c.folderFor(r)
		if err != nil {
			return nil, err
		}
		var atts []map[string]any
		for _, f := range uploads {
			it, err := c.upload(folder, f)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", filepath.Base(f), err)
			}
			id := it.attachmentID()
			atts = append(atts, map[string]any{"id": id, "contentType": "reference", "contentUrl": it.WebURL, "name": it.Name})
			content += `<attachment id="` + id + `"></attachment>`
		}
		msg["attachments"] = atts
	}
	msg["body"] = map[string]string{"contentType": "html", "content": content}
	return msg, nil
}

// Download saves a file shared in Teams (its SharePoint or OneDrive link) into
// dir and returns the path.
func (c *Client) Download(link, dir string) (string, error) {
	if err := c.need("Files.ReadWrite.All"); err != nil {
		return "", err
	}
	share := "u!" + strings.TrimRight(base64.URLEncoding.EncodeToString([]byte(link)), "=")
	var it driveItem
	if err := c.getJSON("/shares/"+share+"/driveItem?$select=name,webUrl,eTag", &it); err != nil {
		return "", err
	}
	if it.Name == "" || strings.ContainsAny(it.Name, `/\`) || it.Name == ".." {
		return "", errors.New("the share has no usable file name")
	}
	b, err := c.do("GET", "/shares/"+share+"/driveItem/content", nil)
	if err != nil {
		return "", err
	}
	p := filepath.Join(dir, it.Name)
	return p, os.WriteFile(p, b, 0o644)
}

type attachment struct {
	ContentType string `json:"contentType"`
	ContentURL  string `json:"contentUrl"`
	Name        string `json:"name"`
}

func files(atts []attachment) []File {
	var out []File
	for _, a := range atts {
		if a.ContentType == "reference" {
			out = append(out, File{Name: a.Name, URL: a.ContentURL})
		}
	}
	return out
}
