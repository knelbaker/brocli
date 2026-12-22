package dashboard

import (
	"context"
	"errors"
	"fmt"

	"roblox-cli/internal/actions"
	"roblox-cli/internal/browser"
)

// actionMenu lists the action scripts in the dashboard's actions directory.
type actionMenu struct {
	dir      string
	list     []actions.Script
	problems []error
	selected int
}

func (d *Dashboard) openActions() *actionMenu {
	list, problems := actions.LoadDir(d.ActionsDir)
	return &actionMenu{dir: d.ActionsDir, list: list, problems: problems}
}

// key handles one key in the menu. It returns the chosen action and whether
// to run it on every running account, or done when the menu should close.
func (m *actionMenu) key(key byte, lone bool) (choice *actions.Script, all, done bool) {
	switch {
	case key == 27 && lone:
		return nil, false, true
	case key == 'j' || key == 'B':
		m.selected = min(max(0, len(m.list)-1), m.selected+1)
	case key == 'k' || key == 'A':
		m.selected = max(0, m.selected-1)
	case (key == '\r' || key == '\n' || key == '*') && len(m.list) > 0:
		return &m.list[m.selected], key == '*', true
	}
	return nil, false, false
}

// actionResult reports a finished action for the notice line.
type actionResult struct {
	line int
	name string
	err  error
}

// runAction starts a on account i's page. It refuses accounts that aren't
// running or are already performing an action.
func (d *Dashboard) runAction(i int, a actions.Script) bool {
	d.mu.RLock()
	row, account := d.rows[i], d.accounts[i]
	d.mu.RUnlock()
	row.mu.Lock()
	page := row.data.ctx
	if !browser.LiveState(row.data.state) || page == nil || row.actionCancel != nil {
		row.mu.Unlock()
		return false
	}
	ctx, cancel := context.WithCancel(page)
	row.actionCancel = cancel
	row.data.action, row.data.actionLog = a.Name, ""
	line := row.data.line
	row.mu.Unlock()
	go func() {
		logf := func(line string) {
			row.mu.Lock()
			row.data.actionLog = line
			row.mu.Unlock()
		}
		end := func(error) {}
		if d.ActionLog != nil {
			name := account.Label()
			if name == "" {
				name = fmt.Sprintf("line-%d", account.Line)
			}
			if f, err := d.ActionLog(name); err == nil {
				defer f.Close()
				logf, end = browser.LogAction(f, a.Name, logf)
			}
		}
		err := browser.Perform(ctx, a, logf)
		end(err)
		cancel()
		row.mu.Lock()
		row.actionCancel, row.data.action, row.data.actionLog = nil, "", ""
		row.mu.Unlock()
		select { // never block once the dashboard has stopped reading
		case d.actionResults <- actionResult{line, a.Name, err}:
		default:
		}
	}()
	return true
}

// runActionAll starts a on every running account that is idle.
func (d *Dashboard) runActionAll(a actions.Script) int {
	d.mu.RLock()
	n := len(d.rows)
	d.mu.RUnlock()
	started := 0
	for i := range n {
		if d.runAction(i, a) {
			started++
		}
	}
	return started
}

// cancelAction stops account i's action, if any. Held keys are released.
func (d *Dashboard) cancelAction(i int) bool {
	d.mu.RLock()
	row := d.rows[i]
	d.mu.RUnlock()
	row.mu.Lock()
	cancel := row.actionCancel
	row.mu.Unlock()
	if cancel == nil {
		return false
	}
	cancel()
	return true
}

func (r actionResult) notice() string {
	switch {
	case r.err == nil:
		return fmt.Sprintf("line %d: %s done", r.line, r.name)
	case errors.Is(r.err, context.Canceled):
		return fmt.Sprintf("line %d: %s cancelled", r.line, r.name)
	case errors.Is(r.err, browser.ErrNotWebPlay):
		return fmt.Sprintf("line %d: %s skipped, not in Web Play", r.line, r.name)
	}
	return fmt.Sprintf("line %d: %s failed (%v)", r.line, r.name, r.err)
}

func (m *actionMenu) view(target accountState, running, width, height int) string {
	s := screen{width: max(0, width-1)}
	s.WriteString("\033[H")
	if width < 56 || height < 10 {
		s.put(cyan, base, " Resize to 56x10 or larger  ·  Esc back")
		return s.String() + "\033[0m\033[J"
	}
	s.put(base, cyan, " ▰ BROCLI ")
	s.put(bright, base, "  Run action")
	s.end(base)
	s.put(lilac, panel, " Selected: "+accountLabel(target, 30)+"  ·  "+target.state)
	s.end(panel)
	s.put(muted, base, "   ACTION")
	s.end(base)
	count := height - 7
	first := max(0, min(m.selected-count/2, len(m.list)-count))
	for i := first; i < min(first+count, len(m.list)); i++ {
		bg := base
		if i == m.selected {
			bg = highlight
		}
		a := m.list[i]
		s.put(mint, bg, "   "+shortLabel(a.Name, s.width-4))
		s.end(bg)
	}
	for s.lines < height-4 {
		s.end(base)
	}
	switch {
	case len(m.problems) > 0:
		s.put(gold, panel, fmt.Sprintf(" %d file(s) skipped: %v", len(m.problems), m.problems[0]))
	case len(m.list) == 0:
		s.put(gold, panel, " No .js action scripts in "+m.dir)
	default:
		s.put(muted, panel, fmt.Sprintf(" %d account(s) running", running))
	}
	s.end(panel)
	s.put(cyan, base, " ↑/↓ move  Enter run on selected  * run on all running")
	s.end(base)
	s.put(muted, base, " Esc dashboard   q quit")
	s.end(base)
	return s.String() + "\033[J"
}
