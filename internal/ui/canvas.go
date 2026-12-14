package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// rgb is a colour that can be mixed; the zero value leaves the terminal's own.
type rgb struct {
	r, g, b uint8
	set     bool
}

func toRGB(c lipgloss.Color) rgb {
	var v rgb
	_, err := fmt.Sscanf(string(c), "#%02x%02x%02x", &v.r, &v.g, &v.b)
	v.set = err == nil
	return v
}

var (
	cBlack, cPanel, cGrey, cDim, cText = toRGB(black), toRGB("#2f343f"), toRGB(visualGrey), toRGB(commentGrey), toRGB(fg)
	cBlue, cGreen, cYellow, cRed       = toRGB(blue), toRGB(green), toRGB(yellow), toRGB(red)
	cPurple, cCyan, cOrange            = toRGB(purple), toRGB(cyan), toRGB(orange)
	cBright                            = toRGB("#e6eaf0")
)

// mix is a t of the way from a to b.
func mix(a, b rgb, t float64) rgb {
	t = min(1, max(0, t))
	m := func(x, y uint8) uint8 { return uint8(float64(x) + (float64(y)-float64(x))*t) }
	return rgb{m(a.r, b.r), m(a.g, b.g), m(a.b, b.b), true}
}

type cell struct {
	ch     rune
	fg, bg rgb
	bold   bool
}

// canvas is a grid of coloured cells, for drawing at a position. Every rune
// put on it must be one cell wide.
type canvas struct {
	w, h  int
	cells []cell
}

func newCanvas(w, h int) *canvas {
	c := &canvas{w: max(0, w), h: max(0, h)}
	c.cells = make([]cell, c.w*c.h)
	for i := range c.cells {
		c.cells[i].ch = ' '
	}
	return c
}

func (c *canvas) at(x, y int) *cell {
	if x < 0 || y < 0 || x >= c.w || y >= c.h {
		return nil
	}
	return &c.cells[y*c.w+x]
}

// put writes s and returns the column after it. What falls outside is cut.
func (c *canvas) put(x, y int, s string, fg rgb, bold ...bool) int {
	for _, r := range s {
		if lipgloss.Width(string(r)) != 1 {
			r = '·' // would push the rest of the row
		}
		if p := c.at(x, y); p != nil {
			p.ch, p.fg, p.bold = r, fg, len(bold) > 0 && bold[0]
		}
		x++
	}
	return x
}

func (c *canvas) fill(x, y, w, h int, bg rgb) {
	for j := y; j < y+h; j++ {
		for i := x; i < x+w; i++ {
			if p := c.at(i, j); p != nil {
				p.bg = bg
			}
		}
	}
}

// pill is the canvas's version of the pill in styles.go.
func (c *canvas) pill(x, y int, s string, bg rgb) int {
	ends := [2]string{"", ""}
	if !getConfig().RoundedPills() {
		c.fill(x, y, 1, 1, bg)
		c.fill(x+1+len([]rune(s)), y, 1, 1, bg)
		ends = [2]string{" ", " "}
	}
	x = c.put(x, y, ends[0], bg)
	c.fill(x, y, len([]rune(s)), 1, bg)
	x = c.put(x, y, s, cBlack, true)
	return c.put(x, y, ends[1], bg)
}

func (c *canvas) box(x, y, w, h int, col rgb, title string, tc rgb) {
	if w < 2 || h < 2 {
		return
	}
	c.put(x, y, "╭"+strings.Repeat("─", w-2)+"╮", col)
	c.put(x, y+h-1, "╰"+strings.Repeat("─", w-2)+"╯", col)
	for j := y + 1; j < y+h-1; j++ {
		c.put(x, j, "│", col)
		c.put(x+w-1, j, "│", col)
	}
	if title != "" {
		c.put(x+2, y, " "+cut(title, w-6)+" ", tc, true)
	}
}

// lines are rows from to to as text with colours.
func (c *canvas) lines(from, to int) []string {
	p := lipgloss.ColorProfile()
	seq := map[[2]rgb]string{}
	codes := func(fg, bg rgb) string {
		k := [2]rgb{fg, bg}
		if s, ok := seq[k]; ok {
			return s
		}
		var parts []string
		if fg.set {
			parts = append(parts, p.Color(fmt.Sprintf("#%02x%02x%02x", fg.r, fg.g, fg.b)).Sequence(false))
		}
		if bg.set {
			parts = append(parts, p.Color(fmt.Sprintf("#%02x%02x%02x", bg.r, bg.g, bg.b)).Sequence(true))
		}
		seq[k] = strings.Join(parts, ";")
		return seq[k]
	}
	var out []string
	for y := max(0, from); y < min(to, c.h); y++ {
		var b strings.Builder
		var last cell
		open := false
		for x := range c.w {
			q := c.cells[y*c.w+x]
			if p != termenv.Ascii && (x == 0 || q.fg != last.fg || q.bg != last.bg || q.bold != last.bold) {
				if open {
					b.WriteString("\x1b[0m")
				}
				s := codes(q.fg, q.bg)
				if q.bold {
					s = strings.TrimSuffix("1;"+s, ";")
				}
				if open = s != ""; open {
					b.WriteString("\x1b[" + s + "m")
				}
			}
			last = q
			b.WriteRune(q.ch)
		}
		if open {
			b.WriteString("\x1b[0m")
		}
		out = append(out, b.String())
	}
	return out
}

// cut shortens s to w columns.
func cut(s string, w int) string {
	r := []rune(s)
	if len(r) <= w {
		return s
	}
	if w < 1 {
		return ""
	}
	return string(r[:w-1]) + "…"
}

// wrap breaks s into at most n lines of w columns, at spaces where it can.
func wrap(s string, w, n int) []string {
	var out []string
	line := ""
	for _, word := range strings.Fields(s) {
		switch {
		case line == "":
			line = word
		case len([]rune(line))+1+len([]rune(word)) <= w:
			line += " " + word
		default:
			out = append(out, cut(line, w))
			line = word
		}
	}
	if line != "" {
		out = append(out, cut(line, w))
	}
	if len(out) > n {
		out = out[:max(0, n)]
		if n > 0 {
			out[n-1] = cut(out[n-1], w-2) + " …"
		}
	}
	return out
}
