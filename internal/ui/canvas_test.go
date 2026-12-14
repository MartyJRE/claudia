package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

func TestCanvas(t *testing.T) {
	prev := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })
	c := newCanvas(10, 3)
	if x := c.put(7, 0, "abcde", cRed, true); x != 12 {
		t.Errorf("put returns the column after, cut or not: %d", x)
	}
	c.put(-1, 1, "xy", cBlue)
	c.put(0, 9, "gone", cBlue)
	c.put(2, 1, "漢", cBlue)
	c.fill(0, 2, 99, 1, cPanel)
	lipgloss.SetColorProfile(termenv.Ascii)
	if got := strings.Join(c.lines(0, 99), "|"); got != "       abc|y ·       |          " {
		t.Errorf("%q", got)
	}
	lipgloss.SetColorProfile(termenv.TrueColor)
	lines := c.lines(0, 3)
	if !strings.Contains(lines[0], "\x1b[1;38;2;224;108;117mabc") || !strings.HasSuffix(lines[0], "\x1b[0m") || !strings.Contains(lines[2], "48;2;") {
		t.Errorf("%q", lines)
	}
	if ansi.Strip(lines[0]) != "       abc" {
		t.Errorf("%q", lines[0])
	}
	c.box(0, 0, 1, 1, cRed, "", cRed)
	if got := mix(cBlack, cBright, 2); got != cBright {
		t.Errorf("mix stays in range: %+v", got)
	}
}

func TestCutWrap(t *testing.T) {
	for _, c := range []struct {
		s    string
		w    int
		want string
	}{{"abc", 3, "abc"}, {"abcd", 3, "ab…"}, {"abc", 0, ""}, {"abc", -4, ""}} {
		if got := cut(c.s, c.w); got != c.want {
			t.Errorf("cut(%q, %d) = %q", c.s, c.w, got)
		}
	}
	if got := strings.Join(wrap("one two three four five", 9, 5), "|"); got != "one two|three|four five" {
		t.Errorf("%q", got)
	}
	if got := strings.Join(wrap("one two three four five", 9, 2), "|"); got != "one two|three …" {
		t.Errorf("%q", got)
	}
	if got := wrap("one", 9, 0); len(got) != 0 {
		t.Errorf("%q", got)
	}
}
