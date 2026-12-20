package dashboard

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"roblox-cli/internal/accounts"
	"strings"
)

type pickerName struct {
	index int
	name  string
}

type filePicker struct {
	cache    *usernameCache
	names    []string
	results  chan pickerName
	cancel   context.CancelFunc
	dir      string
	entries  []os.DirEntry
	selected int
	marked   map[string]bool
	message  string
}

func (p *filePicker) open(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		p.message = "Cannot read directory"
		return
	}
	var files, folders []os.DirEntry
	for _, e := range entries {
		if e.IsDir() {
			folders = append(folders, e)
			continue
		}
		ext := filepath.Ext(e.Name())
		if (ext == ".token" || ext == ".tokens") && (e.Type().IsRegular() || e.Type()&os.ModeSymlink != 0) {
			files = append(files, e)
		}
	}
	p.dir = dir
	p.entries = append(files, folders...)
	p.selected = 0
	p.marked = make(map[string]bool)
	p.loadNames()
	p.message = ""
	if len(files) == 0 {
		p.message = "No .token or .tokens files here"
	}
}

// Workers only read individual account files. The input loop owns the
// visible labels and switches result channels on navigation or refresh.
func (p *filePicker) loadNames() {
	if p.cancel != nil {
		p.cancel()
	}
	p.names = make([]string, len(p.entries))
	if p.cache == nil {
		return
	}
	ctx, cancel := context.WithCancel(p.cache.ctx)
	p.cancel = cancel
	results := make(chan pickerName, len(p.entries))
	p.results = results
	type job struct {
		index int
		path  string
	}
	jobs := make(chan job, len(p.entries))
	for i, e := range p.entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".token" {
			continue
		}
		p.names[i] = "Loading..."
		jobs <- job{i, filepath.Join(p.dir, e.Name())}
	}
	close(jobs)
	for range min(3, len(jobs)) {
		go func() {
			for j := range jobs {
				if ctx.Err() != nil {
					return
				}
				name := "Invalid file"
				if found, err := accounts.Load(j.path); err == nil {
					user := p.cache.resolve(found[0].Token)
					if user.name != "" {
						name = user.name
					} else if expiredLookup(user) {
						name = "Expired"
					} else {
						name = user.problem
					}
				}
				results <- pickerName{j.index, name}
			}
		}()
	}
}

// Return the marked paths when Enter confirms the selection.
func (p *filePicker) key(key byte) []string {
	switch key {
	case 'k', 'A':
		p.selected = max(0, p.selected-1)
	case 'j', 'B':
		p.selected = max(0, min(len(p.entries)-1, p.selected+1))
	case 'g':
		p.selected = 0
	case 'G':
		p.selected = max(0, len(p.entries)-1)
	case 'r':
		p.open(p.dir)
	case 8, 127:
		p.open(filepath.Dir(p.dir))
	case '\n', '\r', ' ', 's':
		if len(p.entries) == 0 {
			return nil
		}
		entry := p.entries[p.selected]
		path := filepath.Join(p.dir, entry.Name())
		if entry.IsDir() && (key == '\n' || key == '\r') && len(p.marked) == 0 {
			p.open(path)
		} else if !entry.IsDir() && (key == ' ' || key == 's') {
			p.marked[path] = !p.marked[path]
		} else if key == '\n' || key == '\r' {
			if len(p.marked) == 0 && !entry.IsDir() {
				return []string{path}
			}
			var paths []string
			for _, e := range p.entries {
				candidate := filepath.Join(p.dir, e.Name())
				if p.marked[candidate] {
					paths = append(paths, candidate)
				}
			}
			return paths
		}
	}
	return nil
}

func (p *filePicker) view(width, height int) string {
	s := screen{width: max(0, width-1)}
	s.WriteString("\033[H")
	if width < 56 || height < 10 {
		s.put(cyan, base, " Resize to 56x10 or larger  ·  q quit")
		return s.String() + "\033[0m\033[J"
	}
	s.put(base, cyan, " ▰ BROCLI ")
	s.put(bright, base, "  Spawn accounts")
	s.end(base)
	putPath := func(color, bg int, path string) {
		label, extra := headerText(path, s.width-s.col-1)
		s.put(color, bg, label)
		s.col += extra
		s.end(bg)
	}
	putPath(lilac, panel, " "+p.dir)
	s.put(muted, base, "   TYPE       USERNAME              FILE")
	s.end(base)
	count := height - 7
	first := max(0, min(p.selected-count/2, len(p.entries)-count))
	for i := first; i < min(first+count, len(p.entries)); i++ {
		e := p.entries[i]
		kind, fg := "Account", mint
		if e.IsDir() {
			kind, fg = "Folder", muted
		} else if filepath.Ext(e.Name()) == ".tokens" {
			kind, fg = "Group", lilac
		}
		bg, mark := base, " "
		if p.marked[filepath.Join(p.dir, e.Name())] {
			mark = "✓"
		}
		if i == p.selected {
			bg = highlight
		}
		s.put(fg, bg, fmt.Sprintf("%s  %-11s", mark, kind))
		name := p.names[i]
		if name == "" {
			name = "-"
		}
		if name == "Invalid file" || strings.Contains(name, " ") {
			fg = gold
		} else if name == "Expired" && kind == "Account" {
			fg = coral
		}
		s.put(fg, bg, fmt.Sprintf("%-22s", shortLabel(name, 20)))
		putPath(bright, bg, e.Name())
	}
	for s.lines < height-4 {
		s.end(base)
	}
	if p.message != "" {
		s.put(gold, panel, " "+p.message)
	} else {
		s.put(muted, panel, " .token   one account    .tokens   launch a group")
	}
	s.end(panel)
	s.put(cyan, base, " ↑/↓ move  Space mark  Enter spawn/open  Backspace up")
	s.end(base)
	s.put(muted, base, " r refresh   Esc dashboard   q quit")
	s.end(base)
	return s.String() + "\033[J"
}
