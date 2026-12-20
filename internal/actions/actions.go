// Package actions parses .action files: named, timed sequences of key presses
// and clicks to send to a Web Play session.
//
// Each line is one step. Blank lines and lines starting with # are ignored,
// and " #" starts a comment on any step except type:
//
//	press space e        tap each key in turn
//	hold w 2s            hold a key for a duration
//	down shift           press a key and keep it held
//	up shift             release a held key
//	wait 500ms           pause
//	click                left-click the centre of the window
//	click 0.25 0.8 right click at a fraction of the window's width and height
//	click 150px 150px    click at a position in CSS pixels from the top left
//	type hello world     type the rest of the line as text
//
// Keys still held when an action ends are released.
package actions

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/chromedp/chromedp/kb"
)

const (
	// Ext is the file extension of action files.
	Ext = ".action"
	// MaxWait bounds a single wait or hold, so a typo like "10h" is caught.
	MaxWait = 10 * time.Minute
	// MaxSteps bounds the length of one action.
	MaxSteps = 1000
	maxText  = 200
)

// Kind is the type of a step.
type Kind int

const (
	Press Kind = iota // tap Key
	Down              // press and hold Key
	Up                // release Key
	Wait              // pause for Duration
	Click             // click Button at (X, Y)
	Type              // type Text
)

// Step is one instruction. Hold lines become Down, Wait, Up.
type Step struct {
	Kind     Kind
	Key      string // key name, as listed in Keys
	Duration time.Duration
	X, Y     float64 // fraction of the window (0 to 1), or CSS pixels if Pixels
	Pixels   bool
	Button   string // "left" or "right"
	Text     string
}

// Action is a named sequence of steps.
type Action struct {
	Name  string
	Steps []Step
}

// Keys maps key names in action files to the characters chromedp's kb
// package encodes them from. Letters and digits map to themselves.
var Keys = map[string]rune{
	"space": ' ', "enter": r(kb.Enter), "tab": r(kb.Tab), "escape": r(kb.Escape), "backspace": r(kb.Backspace),
	"shift": r(kb.Shift), "ctrl": r(kb.Control), "alt": r(kb.Alt),
	"up": r(kb.ArrowUp), "down": r(kb.ArrowDown), "left": r(kb.ArrowLeft), "right": r(kb.ArrowRight),
	"f1": r(kb.F1), "f2": r(kb.F2), "f3": r(kb.F3), "f4": r(kb.F4), "f5": r(kb.F5), "f6": r(kb.F6),
	"f7": r(kb.F7), "f8": r(kb.F8), "f9": r(kb.F9), "f10": r(kb.F10), "f11": r(kb.F11), "f12": r(kb.F12),
	"-": '-', "=": '=', "[": '[', "]": ']', ";": ';', "'": '\'', ",": ',', ".": '.', "/": '/', "`": '`',
}

func r(key string) rune { return []rune(key)[0] }

func init() {
	for c := 'a'; c <= 'z'; c++ {
		Keys[string(c)] = c
	}
	for c := '0'; c <= '9'; c++ {
		Keys[string(c)] = c
	}
}

// Parse reads an action. Errors name the line but never echo its text.
func Parse(name string, r io.Reader) (Action, error) {
	a := Action{Name: name}
	scanner := bufio.NewScanner(r)
	held := map[string]bool{}
	for line := 1; scanner.Scan(); line++ {
		text := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\ufeff"))
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		steps, err := parseLine(text, held)
		if err != nil {
			return Action{}, fmt.Errorf("%s line %d: %w", name, line, err)
		}
		a.Steps = append(a.Steps, steps...)
		if len(a.Steps) > MaxSteps {
			return Action{}, fmt.Errorf("%s: more than %d steps", name, MaxSteps)
		}
	}
	if scanner.Err() != nil {
		return Action{}, fmt.Errorf("%s: cannot read file or line too long", name)
	}
	if len(a.Steps) == 0 {
		return Action{}, fmt.Errorf("%s: no steps", name)
	}
	return a, nil
}

func parseLine(text string, held map[string]bool) ([]Step, error) {
	verb, rest, _ := strings.Cut(text, " ")
	if !strings.EqualFold(verb, "type") {
		// A trailing comment starts at " #". Typed text keeps its #.
		rest, _, _ = strings.Cut(rest, " #")
		rest, _, _ = strings.Cut(rest, "\t#")
	}
	rest = strings.TrimSpace(rest)
	args := strings.Fields(rest)
	switch strings.ToLower(verb) {
	case "press":
		if len(args) == 0 {
			return nil, errors.New("press needs at least one key")
		}
		var steps []Step
		for _, k := range args {
			key, err := keyName(k)
			if err != nil {
				return nil, err
			}
			steps = append(steps, Step{Kind: Press, Key: key})
		}
		return steps, nil
	case "hold":
		if len(args) != 2 {
			return nil, errors.New("use: hold KEY DURATION")
		}
		key, err := keyName(args[0])
		if err != nil {
			return nil, err
		}
		d, err := duration(args[1])
		if err != nil {
			return nil, err
		}
		return []Step{{Kind: Down, Key: key}, {Kind: Wait, Duration: d}, {Kind: Up, Key: key}}, nil
	case "down", "up":
		if len(args) != 1 {
			return nil, fmt.Errorf("use: %s KEY", strings.ToLower(verb))
		}
		key, err := keyName(args[0])
		if err != nil {
			return nil, err
		}
		if strings.ToLower(verb) == "down" {
			held[key] = true
			return []Step{{Kind: Down, Key: key}}, nil
		}
		if !held[key] {
			return nil, fmt.Errorf("up %s without a matching down", key)
		}
		delete(held, key)
		return []Step{{Kind: Up, Key: key}}, nil
	case "wait":
		if len(args) != 1 {
			return nil, errors.New("use: wait DURATION")
		}
		d, err := duration(args[0])
		if err != nil {
			return nil, err
		}
		return []Step{{Kind: Wait, Duration: d}}, nil
	case "click":
		step := Step{Kind: Click, X: 0.5, Y: 0.5, Button: "left"}
		if n := len(args); n > 0 && (args[n-1] == "left" || args[n-1] == "right") {
			step.Button, args = args[n-1], args[:n-1]
		}
		switch len(args) {
		case 0:
		case 2:
			var xPx, yPx bool
			var err error
			if step.X, xPx, err = position(args[0]); err != nil {
				return nil, err
			}
			if step.Y, yPx, err = position(args[1]); err != nil {
				return nil, err
			}
			if xPx != yPx {
				return nil, errors.New("give both click coordinates in px or both as fractions")
			}
			step.Pixels = xPx
		default:
			return nil, errors.New("use: click [X Y] [left|right], with X Y as fractions or as px")
		}
		return []Step{step}, nil
	case "type":
		if rest == "" {
			return nil, errors.New("type needs text")
		}
		if len([]rune(rest)) > maxText {
			return nil, fmt.Errorf("type text is longer than %d characters", maxText)
		}
		if strings.ContainsFunc(rest, func(r rune) bool { return !unicode.IsPrint(r) }) {
			return nil, errors.New("type text contains control characters")
		}
		return []Step{{Kind: Type, Text: rest}}, nil
	}
	return nil, errors.New("unknown step; use press, hold, down, up, wait, click or type")
}

func keyName(s string) (string, error) {
	key := strings.ToLower(s)
	if _, ok := Keys[key]; !ok {
		return "", errors.New("unknown key; use a letter, digit, punctuation, space, enter, tab, escape, backspace, shift, ctrl, alt, up, down, left, right or f1-f12")
	}
	return key, nil
}

func duration(s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, errors.New("duration must look like 500ms, 2s or 1m")
	}
	if d > MaxWait {
		return 0, fmt.Errorf("duration is longer than %v", MaxWait)
	}
	return d, nil
}

// position reads "0.25" as a fraction of the window or "150px" as pixels.
func position(s string) (v float64, pixels bool, err error) {
	if n, ok := strings.CutSuffix(strings.ToLower(s), "px"); ok {
		v, err = strconv.ParseFloat(n, 64)
		if err != nil || v < 0 || v > 10000 {
			return 0, false, errors.New("pixel click position must be between 0px and 10000px")
		}
		return v, true, nil
	}
	v, err = strconv.ParseFloat(s, 64)
	if err != nil || v < 0 || v > 1 {
		return 0, false, errors.New("click position must be a fraction between 0 and 1, or pixels like 150px")
	}
	return v, false, nil
}

// LoadDir reads every .action file in dir, sorted by name. A missing
// directory is not an error. Files that fail to parse are reported in errs
// and skipped.
func LoadDir(dir string) (list []Action, errs []error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, []error{errors.New("cannot read actions directory")}
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != Ext {
			continue
		}
		name := strings.TrimSuffix(e.Name(), Ext)
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: cannot open", name))
			continue
		}
		a, err := Parse(name, io.LimitReader(f, 1<<20))
		f.Close()
		if err != nil {
			errs = append(errs, err)
			continue
		}
		list = append(list, a)
	}
	slices.SortFunc(list, func(a, b Action) int { return strings.Compare(a.Name, b.Name) })
	return list, errs
}

// DefaultDir is ~/.config/brocli/actions, or "" without a home directory.
func DefaultDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "brocli", "actions")
}
