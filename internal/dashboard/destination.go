package dashboard

import (
	"fmt"
	"roblox-cli/resolve"
	"strconv"
)

const (
	placeMode = iota
	playerMode
	usernameMode
	modeCount
)

var modes = [modeCount]string{"Place ID", "Player ID", "Username"}

type destinationPrompt struct {
	files                 []string
	mode                  int
	id, username, message string
	escape                byte
}

func (p *destinationPrompt) input() *string {
	if p.mode == usernameMode {
		return &p.username
	}
	return &p.id
}

func (p *destinationPrompt) move(delta int) {
	p.mode = (p.mode + delta + modeCount) % modeCount
	p.message = ""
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
			case 'C':
				p.move(1)
			case 'D':
				p.move(-1)
			}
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
				p.message = "Player ID must be a positive decimal number"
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
	for i, label := range modes {
		if i == p.mode {
			s.put(bright, highlight, " ● "+label+" ")
		} else {
			s.put(muted, base, " ○ "+label+" ")
		}
	}
	s.end(base)
	hint := [modeCount]string{" Join a game by its place ID", " Join the game a player is in", " Use the Roblox username, not the display name"}[p.mode]
	s.put(bright, base, "   Enter "+modes[p.mode]+": "+*p.input()+"_")
	s.end(base)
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
