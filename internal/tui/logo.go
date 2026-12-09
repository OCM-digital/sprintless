package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// The Sprintless mark, drawn with half blocks: two bars and the fold between
// them.
var mark = []string{
	"    ▄█████████████▀",
	"  ▄██▀▀▀▀▀▀▀▀▀▀▀▀▀ ",
	"  ███▄▄▄▄▄▄▄▄▄     ",
	"   ▀▀▀▀▀▀▀▀▀███    ",
	" ▄▄▄▄▄▄▄▄▄▄▄██▀    ",
	"▄███████████▀      ",
}

// The letters of the name, one character for each half of a cell, and how
// far down from the top of a capital each one starts.
var letters = map[rune]struct {
	top  int
	rows []string
}{
	'S': {0, []string{".####.", "##..##", "##....", ".####.", "....##", "##..##", ".####."}},
	'p': {2, []string{"#####.", "##..##", "##..##", "##..##", "#####.", "##....", "##...."}},
	'r': {2, []string{"##.##", "###..", "##...", "##...", "##..."}},
	'i': {0, []string{"##", "..", "##", "##", "##", "##", "##"}},
	'n': {2, []string{"#####.", "##..##", "##..##", "##..##", "##..##"}},
	't': {0, []string{".##..", ".##..", "#####", ".##..", ".##..", ".##..", "..###"}},
	'l': {0, []string{"##", "##", "##", "##", "##", "##", "##"}},
	'e': {2, []string{".####.", "##..##", "######", "##....", ".####."}},
	's': {2, []string{".#####", "##....", ".####.", "....##", "#####."}},
}

// wordmark draws the name as tall as the mark, sitting a little below its top.
var wordmark = func() []string {
	const top = 3
	grid := make([][]bool, 2*len(mark))
	for _, r := range "Sprintless" {
		l := letters[r]
		at := len(grid[0])
		if at > 0 {
			at++ // the space between two letters
		}
		for y := range grid {
			grid[y] = append(grid[y], make([]bool, at+len(l.rows[0])-len(grid[y]))...)
		}
		for y, row := range l.rows {
			for x, c := range row {
				grid[top+l.top+y][at+x] = c == '#'
			}
		}
	}
	lines := make([]string, len(mark))
	for i := range lines {
		var b strings.Builder
		for x := range grid[0] {
			switch up, down := grid[2*i][x], grid[2*i+1][x]; {
			case up && down:
				b.WriteRune('█')
			case up:
				b.WriteRune('▀')
			case down:
				b.WriteRune('▄')
			default:
				b.WriteRune(' ')
			}
		}
		lines[i] = b.String()
	}
	return lines
}()

// logo is the mark in the colour of Sprintless with the name next to it.
func logo() string {
	lines := make([]string, len(mark))
	for i := range mark {
		orange := brand
		if i == 2 || i == 3 {
			orange = brandDeep // the fold lies in the shade
		}
		lines[i] = col(orange).Render(mark[i]) + "  " + col(pal.ink).Render(wordmark[i])
	}
	return strings.Join(lines, "\n")
}

var logoWidth = lipgloss.Width(mark[0]) + 2 + lipgloss.Width(wordmark[0])
