package dashboard

import (
	"context"
	"fmt"
	"roblox-cli/internal/accounts"
	"roblox-cli/internal/favorites"
	"roblox-cli/resolve"
	"strconv"
)

const (
	favoriteMode = iota
	usernameMode
	placeMode
	playerMode
	modeCount
)

var modes = [modeCount]struct{ tab, field, hint string }{
	favoriteMode: {"Favorite games", "", " ↑/↓ select a game"},
	usernameMode: {"Join by username", "Username", " Use the Roblox username, not the display name"},
	placeMode:    {"Join by place ID", "Place ID", " Join a game by its place ID"},
	playerMode:   {"Join by user ID", "User ID", " Join the game a player is in"},
}

type destinationPrompt struct {
	ctx                   context.Context
	lookup                func(context.Context, string, string) (string, error)
	files                 []string
	places                []string
	names                 []string
	results               chan pickerName
	cancel                context.CancelFunc
	selected              int
	mode                  int
	id, username, message string
	escape                byte
}

func newDestinationPrompt(ctx context.Context, files []string, lookup func(context.Context, string, string) (string, error)) *destinationPrompt {
	p := &destinationPrompt{ctx: ctx, files: files, lookup: lookup}
	p.move(0)
	return p
}

func (p *destinationPrompt) input() *string {
	if p.mode == usernameMode {
		return &p.username
	}
	return &p.id
}

func (p *destinationPrompt) move(delta int) {
	p.stopNames()
	p.mode = (p.mode + delta + modeCount) % modeCount
	p.message = ""
	if p.mode == favoriteMode {
		var err error
		p.places, err = favorites.Load()
		p.selected = 0
		p.names = make([]string, len(p.places))
		if err != nil {
			p.message = "Cannot load favorites: " + err.Error()
		} else {
			p.lookupNames(p.ctx, p.lookup)
		}
	}
}

func (p *destinationPrompt) stopNames() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
		p.results = nil
	}
}

func (p *destinationPrompt) lookupNames(parent context.Context, lookup func(context.Context, string, string) (string, error)) {
	if len(p.files) == 0 || len(p.places) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	p.cancel = cancel
	results := make(chan pickerName, len(p.places))
	p.results = results
	ids, file := p.places, p.files[0]
	go func() {
		list, err := accounts.Load(file)
		for i, id := range ids {
			if ctx.Err() != nil {
				return
			}
			name := ""
			if err == nil && len(list) > 0 {
				name, _ = lookup(ctx, list[0].Token, id)
			}
			if name == "" {
				name = "Name unavailable"
			}
			results <- pickerName{i, name}
		}
	}()
}

// Arrow keys arrive as ESC [ C/D or ESC O C/D, sometimes across reads.
// The input loop handles a standalone Escape after the terminal timeout.
func (p *destinationPrompt) key(key byte) bool {
	if p.escape != 0 {
		prefix := p.escape
		p.escape = 0
		if prefix == 27 && (key == '[' || key == 'O') {
			p.escape = key
		} else if prefix != 27 {
			switch key {
			case 'A', 'B':
				if p.mode == favoriteMode {
					if key == 'A' {
						p.selected = max(0, p.selected-1)
					} else if p.selected+1 < len(p.places) {
						p.selected++
					}
				}
			case 'C':
				p.move(1)
			case 'D':
				p.move(-1)
			}
		}
		return false
	}
	if p.mode == favoriteMode && key != 27 && key != '\t' {
		if (key == '\r' || key == '\n') && len(p.places) > 0 {
			p.id = p.places[p.selected]
			return true
		}
		return false
	}
	input := p.input()
	switch key {
	case 27:
		p.escape = 27
	case '\r', '\n':
		switch p.mode {
		case usernameMode:
			if p.username == "" {
				p.message = "Enter a Roblox username"
				return false
			}
		case playerMode:
			if n, err := strconv.ParseUint(p.id, 10, 64); err != nil || n == 0 {
				p.message = "User ID must be a positive decimal number"
				return false
			}
		default:
			if _, err := resolve.PlaceURL(p.id); err != nil {
				p.message = err.Error()
				return false
			}
		}
		return true
	case '\t':
		p.move(1)
	case 8, 127:
		if len(*input) > 0 {
			*input = (*input)[:len(*input)-1]
		}
		p.message = ""
	default:
		digit := key >= '0' && key <= '9'
		letter := key >= 'a' && key <= 'z' || key >= 'A' && key <= 'Z'
		if len(*input) < 20 && (digit || p.mode == usernameMode && (letter || key == '_')) {
			*input += string(key)
			p.message = ""
		}
	}
	return false
}

func (p *destinationPrompt) view(width, height int) string {
	s := screen{width: max(0, width-1)}
	s.WriteString("\033[H")
	s.put(base, cyan, " ▰ BROCLI ")
	s.put(bright, base, "  Choose destination")
	s.end(base)
	s.put(lilac, panel, fmt.Sprintf(" %d selected file(s)", len(p.files)))
	s.end(panel)
	s.put(muted, base, "   SEND ACCOUNTS TO")
	s.end(base)
	for i, mode := range modes {
		label := mode.tab
		if s.col > 0 && s.col+len(label)+4 > s.width {
			s.end(base)
		}
		if i == p.mode {
			s.put(bright, highlight, " ● "+label+" ")
		} else {
			s.put(muted, base, " ○ "+label+" ")
		}
	}
	s.end(base)
	hint := modes[p.mode].hint
	if p.mode == favoriteMode {
		count := max(1, height-s.lines-4)
		first := max(0, min(p.selected-count/2, len(p.places)-count))
		if len(p.places) == 0 && p.message == "" {
			s.put(muted, base, "   No favorite games yet")
			s.end(base)
			hint = " Save with brocli --favorite <place-id>"
		}
		for i := first; i < min(first+count, len(p.places)); i++ {
			label := p.names[i]
			if label == "" {
				label = "Loading..."
			}
			label, extra := headerText(label, max(0, s.width-3))
			if i == p.selected {
				s.put(bright, highlight, " › "+label)
			} else {
				s.put(muted, base, "   "+label)
			}
			s.col += extra
			s.end(base)
		}
	} else {
		s.put(bright, base, "   Enter "+modes[p.mode].field+": "+*p.input()+"_")
		s.end(base)
	}
	for s.lines < height-4 {
		s.end(base)
	}
	if p.message != "" {
		s.put(gold, panel, " "+p.message)
	} else {
		s.put(muted, panel, hint)
	}
	s.end(panel)
	s.put(cyan, base, " ←/→ or Tab switch   Enter launch")
	s.end(base)
	s.put(muted, base, " Esc accounts   Ctrl+C quit")
	s.end(base)
	return s.String() + "\033[J"
}
