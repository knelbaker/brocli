package dashboard

import (
	"fmt"
	"roblox-cli/internal/browser"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	base      = 234
	panel     = 235
	highlight = 24
	bright    = 255
	muted     = 249
	edge      = 242
	mint      = 121
	cyan      = 87
	lilac     = 147
	coral     = 210
	gold      = 222
)

// Keep the most recent 24 host CPU samples. A gap means no reading.
func cpuHistory(history, cpu string) string {
	points := []rune(history)
	point := '·'
	if n, err := strconv.Atoi(strings.TrimSuffix(cpu, "%")); err == nil {
		point = []rune("▁▂▃▄▅▆▇█")[min(7, max(0, n*8/100))]
	}
	points = append(points, point)
	return string(points[max(0, len(points)-24):])
}

// All display glyphs are single-cell. Clip text before applying ANSI styles.
type screen struct {
	strings.Builder
	width, col, lines int
}

func (s *screen) put(fg, bg int, text string) {
	space := s.width - s.col
	if space <= 0 {
		return
	}
	if utf8.RuneCountInString(text) > space {
		text = string([]rune(text)[:space])
	}
	fmt.Fprintf(&s.Builder, "\033[38;5;%d;48;5;%dm%s", fg, bg, text)
	s.col += utf8.RuneCountInString(text)
}

func (s *screen) end(bg int) {
	s.put(muted, bg, strings.Repeat(" ", s.width-s.col))
	s.WriteString("\033[0m\033[K\r\n")
	s.col = 0
	s.lines++
}

// stateLabel is the status shown for a row. A ready session ("Running", or
// "In game" once presence confirms it) reads "In-game: <place ID>".
func stateLabel(r accountState) string {
	if r.state == "Running" || r.state == browser.StateInGame {
		if r.placeID != "" {
			return "In-game: " + r.placeID
		}
		return "In-game"
	}
	return r.state
}

func statusStyle(state string) (int, string) {
	switch state {
	case "Running":
		return mint, "●"
	case browser.StateInGame:
		return cyan, "▶"
	case browser.StateNotInGame:
		return gold, "◇"
	case browser.StateSignedOut, browser.StateChallenge:
		return coral, "!"
	case "Failed", "Load error":
		return coral, "×"
	case "Stopped", "Queued":
		return muted, "○"
	default:
		return gold, "◌"
	}
}

func accountLabel(r accountState, limit int) string {
	name := r.name
	if name == "" {
		name = fmt.Sprintf("line %d", r.line)
	}
	return shortLabel(name, limit)
}

func shortLabel(name string, limit int) string {
	name = strings.Map(func(c rune) rune {
		if c < 32 || c > 126 {
			return '?'
		}
		return c
	}, name)
	if len(name) > limit {
		name = name[:limit-1] + "…"
	}
	return name
}

// A Roblox title may include emoji or wide characters. Reserve up to two
// cells per non-ASCII rune and keep terminal control sequences out.
func headerText(text string, limit int) (string, int) {
	var b strings.Builder
	extra := 0
	for _, c := range text {
		if !unicode.IsPrint(c) {
			c = ' '
		}
		cells := 1
		if c > 126 {
			cells = 2
		}
		if cells > limit {
			b.WriteRune('…')
			break
		}
		limit -= cells
		extra += cells - 1
		b.WriteRune(c)
	}
	return b.String(), extra
}

func (s *screen) title(rows []accountState, selected int, driver string) {
	r := rows[selected]
	place := r.placeName
	if place == "" && r.placeID != "" {
		place = "Place " + r.placeID
		for _, other := range rows {
			if other.placeID == r.placeID && other.placeName != "" {
				place = other.placeName
				break
			}
		}
	}
	if place == "" {
		place = "Resolving place..."
		if r.state == "Stopped" || browser.FailedState(r.state) {
			place = "No active place"
		}
	}
	adapter, adapterExtra := headerText(available(r.adapter), 22)
	if s.width >= 75 && driver != "" && strings.HasPrefix(strings.ToLower(adapter), "nvidia") {
		adapter += "  ·  Driver " + driver
	}
	s.put(base, cyan, " ▰ BROCLI ")
	label := "  GPU  " + adapter + " "
	name, extra := headerText(place, s.width-s.col-utf8.RuneCountInString(label)-adapterExtra-3)
	s.put(bright, base, "  "+name)
	s.col += extra + adapterExtra
	s.put(lilac, base, fmt.Sprintf("%*s", s.width-s.col, label))
	s.end(base)
}

func renderDashboard(rows []accountState, m measurements, selected, width, height int, notice string) string {
	s := screen{width: max(0, width-1)}
	s.WriteString("\033[H")
	if width < 56 || height < 10 {
		s.put(cyan, base, " Resize to 56x10 or larger  ·  q quit")
		return s.String() + "\033[0m\033[J"
	}
	running, failed := 0, 0
	pids := map[int]int{}
	for _, r := range rows {
		if r.pid > 0 {
			pids[r.pid]++
		}
		switch {
		case browser.LiveState(r.state):
			running++
		case browser.FailedState(r.state), r.state == "Load error":
			failed++
		}
	}
	cpu, rss := m.totals(pids)
	browserLabel := "browsers"
	if len(pids) == 1 {
		browserLabel = "browser"
	}
	roomy := height >= 16
	wide := width >= 76
	s.title(rows, selected, m.nvidiaDriver)
	if wide {
		s.put(lilac, base, "  SESSIONS ")
	}
	s.put(mint, base, fmt.Sprintf("  ● %d/%d running", running, len(rows)))
	failColor := muted
	if failed > 0 {
		failColor = coral
	}
	s.put(failColor, base, fmt.Sprintf("  %d failed", failed))
	browsers := fmt.Sprintf("%d %s ", len(pids), browserLabel)
	s.put(lilac, base, fmt.Sprintf("%*s", max(len(browsers)+1, s.width-s.col), browsers))
	s.end(base)

	if roomy {
		s.put(edge, base, "╭─")
		s.put(cyan, base, " RESOURCES ")
		s.put(edge, base, strings.Repeat("─", s.width-s.col-1)+"╮")
		s.end(base)
	}
	metric := func(color int, label, value, mem string) {
		s.put(edge, panel, "│ ")
		s.put(color, panel, fmt.Sprintf("%-10s", label))
		s.put(bright, panel, fmt.Sprintf(" CPU %-7s  %s", value, mem))
		if wide && label == "Host" {
			s.put(cyan, panel, fmt.Sprintf("%*s", s.width-s.col-2, m.history))
		}
		s.put(edge, panel, fmt.Sprintf("%*s", s.width-s.col, "│"))
		s.end(panel)
	}
	metric(lilac, "Browsers", cpu, "RSS "+rss)
	metric(cyan, "Host", available(m.cpu), "RAM "+available(m.ram))
	gpu := m.gpu
	if gpu == "" {
		gpu = "GPU n/a"
	}
	s.put(edge, panel, "│ ")
	s.put(muted, panel, fmt.Sprintf("%-*.*s", s.width-4, s.width-4, gpu))
	s.put(edge, panel, " │")
	s.end(panel)
	if roomy {
		s.put(edge, base, "╰"+strings.Repeat("─", s.width-2)+"╯")
		s.end(base)
	} else if height > 10 {
		s.put(edge, base, strings.Repeat("─", s.width))
		s.end(base)
	}

	// Reserve space for the numeric columns before expanding names and meters.
	bar := 0
	if wide {
		bar = min(18, width-69)
	}
	// On small screens the selected browser PID is still in the detail line.
	showPID := width >= 65
	nameWidth := s.width - 48 - bar
	if showPID {
		nameWidth -= 9
	}
	// The status column grows to fit labels such as "In-game: 5208655184",
	// taking the room from the account names, which keep at least 8 columns.
	stateWidth := 11
	for _, r := range rows {
		stateWidth = max(stateWidth, len(stateLabel(r)))
	}
	extra := stateWidth - 11
	fromNames := min(extra, max(0, nameWidth-8))
	fromBar := min(extra-fromNames, bar)
	nameWidth -= fromNames
	bar -= fromBar
	stateWidth = 11 + fromNames + fromBar
	s.put(muted, base, fmt.Sprintf(" %5s  %-*s  %-*s", "ID", nameWidth, "ACCOUNT", stateWidth+2, "STATUS"))
	s.put(muted, base, "ANTI-AFK")
	if showPID {
		s.put(muted, base, "      PID")
	}
	s.put(muted, base, fmt.Sprintf(" %*s %8s", 7+bar, "BUSY", "JS MiB"))
	s.end(base)
	count := height - s.lines - 3
	first := max(0, min(selected-count/2, len(rows)-count))
	for i := first; i < min(len(rows), first+count); i++ {
		r := rows[i]
		page := m.pages[r.ctx]
		pid := "–"
		if r.pid > 0 {
			pid = fmt.Sprint(r.pid)
		}
		bg, marker := base, " "
		if i%2 == 1 {
			bg = panel
		}
		if i == selected {
			bg, marker = highlight, "▎"
		}
		s.put(cyan, bg, marker)
		s.put(muted, bg, fmt.Sprintf("%5d  ", r.line))
		s.put(bright, bg, fmt.Sprintf("%-*s  ", nameWidth, accountLabel(r, nameWidth)))
		color, icon := statusStyle(r.state)
		state := shortLabel(stateLabel(r), stateWidth)
		if r.action != "" {
			color, icon, state = cyan, "▶", shortLabel(r.action, stateWidth-1)
		}
		s.put(color, bg, fmt.Sprintf("%s %-*s", icon, stateWidth, state))
		timer, shade := "–", muted
		if r.clickIn > 0 {
			timer = fmt.Sprintf("%02d:%02d", r.clickIn/time.Minute, r.clickIn%time.Minute/time.Second)
			shade = cyan
			if r.clickIn <= time.Minute {
				shade = gold
			}
		}
		s.put(shade, bg, fmt.Sprintf(" %7s", timer))
		if showPID {
			s.put(muted, bg, fmt.Sprintf(" %8s", pid))
		}
		s.put(muted, bg, " ")
		if bar > 0 {
			n, _ := strconv.ParseFloat(strings.TrimSuffix(page.busy, "%"), 64)
			filled := max(0, min(bar, int(n*float64(bar)/100+.5)))
			s.put(cyan, bg, strings.Repeat("━", filled))
			s.put(edge, bg, strings.Repeat("─", bar-filled))
		}
		s.put(bright, bg, fmt.Sprintf("%7s", available(page.busy)))
		s.put(lilac, bg, fmt.Sprintf(" %8s", available(page.heap)))
		s.end(bg)
	}
	for s.lines < height-3 {
		s.end(base)
	}
	r := rows[selected]
	s.put(base, lilac, " ◆ ")
	if notice != "" {
		s.put(gold, panel, " "+notice)
	} else if r.action != "" {
		s.put(cyan, panel, " ▶ "+shortLabel(r.action, 20))
		if r.actionLog != "" {
			s.put(bright, panel, "  "+shortLabel(r.actionLog, max(1, s.width-s.col-14)))
		}
		s.put(muted, panel, "  ·  c cancel")
	} else if r.failure != "" {
		s.put(coral, panel, " "+r.failure)
	} else if r.usernameProblem != "" {
		s.put(gold, panel, " Username lookup: "+shortLabel(r.usernameProblem, 20)+"  ·  r retry")
	} else if r.pid != 0 {
		pct, mem := m.totals(map[int]int{r.pid: 1})
		s.put(bright, panel, fmt.Sprintf(" PID %d   CPU %s   RSS %s", r.pid, pct, mem))
		if pids[r.pid] > 1 {
			s.put(lilac, panel, fmt.Sprintf("   shared by %d", pids[r.pid]))
		}
	} else {
		s.put(bright, panel, " "+stateLabel(r))
	}
	s.end(panel)
	s.put(cyan, base, fmt.Sprintf(" %d/%d   j/k", selected+1, len(rows)))
	s.put(muted, base, " move  ")
	s.put(coral, base, "x")
	s.put(muted, base, " stop  ")
	s.put(mint, base, "s")
	s.put(muted, base, " start  ")
	s.put(cyan, base, "a")
	s.put(muted, base, " spawn  ")
	s.put(cyan, base, "e")
	s.put(muted, base, " action  ")
	if r.action != "" {
		s.put(coral, base, "c")
		s.put(muted, base, " cancel  ")
	}
	if wide {
		s.put(cyan, base, "g/G")
		s.put(muted, base, " first/last  ")
	}
	if s.col+len("w watch  q quit") <= s.width {
		s.put(cyan, base, "w")
		s.put(muted, base, " watch  ")
	}
	s.put(cyan, base, "q")
	s.put(muted, base, " quit")
	s.end(base)
	return s.String() + "\033[J"
}
