package tui

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
)

// A zone is a part of the screen that can be pointed at. What is drawn is
// wrapped in a pair of marks that take up no room; when the whole screen is
// put together the marks are taken out again, and where they were says where
// the zone is.

type zone struct {
	id             string
	x0, y0, x1, y1 int // from the first cell to the one after the last, on the last line
}

// zone makes s something to click on.
func (a *app) zone(id, s string) string {
	a.ids = append(a.ids, id)
	m := fmt.Sprintf("\x1b[%dz", len(a.ids)-1)
	return m + s + m
}

// findZones takes the marks out of the screen and says where the zones are.
func findZones(screen string, ids []string) (string, []zone) {
	var out strings.Builder
	var zones []zone
	open := map[int]int{} // mark → its place in zones
	x, y := 0, 0
	for i := 0; i < len(screen); {
		switch c := screen[i]; {
		case c == '\n':
			out.WriteByte(c)
			x, y, i = 0, y+1, i+1
		case c == '\x1b' && i+1 < len(screen) && screen[i+1] == '[':
			end := i + 2
			for end < len(screen) && (screen[end] < 0x40 || screen[end] > 0x7e) {
				end++
			}
			seq := screen[i:min(end+1, len(screen))]
			i += len(seq)
			if !strings.HasSuffix(seq, "z") {
				out.WriteString(seq)
				break
			}
			n, err := strconv.Atoi(seq[2 : len(seq)-1])
			if err != nil || n >= len(ids) {
				break
			}
			if at, ok := open[n]; ok {
				zones[at].x1, zones[at].y1 = x, y
				delete(open, n)
			} else {
				open[n] = len(zones)
				zones = append(zones, zone{id: ids[n], x0: x, y0: y, x1: x, y1: y})
			}
		case c == '\x1b':
			out.WriteByte(c)
			i++
		default:
			end := i
			for end < len(screen) && screen[end] != '\n' && screen[end] != '\x1b' {
				end++
			}
			out.WriteString(screen[i:end])
			x += lipgloss.Width(screen[i:end])
			i = end
		}
	}
	// A zone cut off at the edge of the screen has no end; it gets none.
	kept := zones[:0]
	for at, z := range zones {
		cut := false
		for _, o := range open {
			cut = cut || o == at
		}
		if !cut {
			kept = append(kept, z)
		}
	}
	return out.String(), kept
}

// zoneAt says which zone a cell is in. The one drawn last wins, so a button
// inside a row is the button.
func zoneAt(zones []zone, x, y int) string {
	for i := len(zones) - 1; i >= 0; i-- {
		z := zones[i]
		if y >= z.y0 && y <= z.y1 && x >= z.x0 && x < z.x1 {
			return z.id
		}
	}
	return ""
}
