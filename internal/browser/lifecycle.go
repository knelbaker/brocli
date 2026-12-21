package browser

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/runtime"

	"roblox-cli/resolve"
)

// Row states from the Web Play client's [LIFECYCLE] console lines. A session
// is ready, "Running", once the default loading screen is removed.
const (
	// StateJoining: game scripts are starting before the first join.
	StateJoining = "Joining"
	// StateJoined: the first join succeeded; the loading screen is still up.
	StateJoined = "Joined"
	// StateTeleporting: game scripts are starting again after a teleport.
	StateTeleporting = "Teleporting"
)

// LoadingState reports whether the session is between page load and ready.
func LoadingState(state string) bool {
	return state == StateJoining || state == StateJoined || state == StateTeleporting
}

// noLifecycleAfter is how long after page load a session waits for its first
// [LIFECYCLE] line before it falls back to treating the loaded page as ready.
const noLifecycleAfter = 3 * time.Minute

// lifecycle follows one session's [LIFECYCLE] lines.
type lifecycle struct {
	joined bool   // joinGameSucceeded or a removed loading screen was seen
	place  string // place ID from the last defaultLoadingScreenRemoved
}

// lifecycleChange is what one console line changes: a new row state, and a
// place ID when the game reports which place is rendering.
type lifecycleChange struct {
	state, place string
}

// step returns what line changes, and false if it is not a lifecycle line.
//
//	ugcGameLuaWillStart             first load or a teleport
//	joinGameSucceeded               the first join only
//	defaultLoadingScreenRemoved placeId=N   rendering: ready
func (l *lifecycle) step(line string) (lifecycleChange, bool) {
	event, ok := strings.CutPrefix(strings.TrimSpace(line), "[LIFECYCLE]")
	if !ok {
		return lifecycleChange{}, false
	}
	fields := strings.Fields(event)
	if len(fields) == 0 {
		return lifecycleChange{}, false
	}
	switch fields[0] {
	case "ugcGameLuaWillStart":
		if l.joined {
			return lifecycleChange{state: StateTeleporting}, true
		}
		return lifecycleChange{state: StateJoining}, true
	case "joinGameSucceeded":
		l.joined = true
		return lifecycleChange{state: StateJoined}, true
	case "defaultLoadingScreenRemoved":
		l.joined = true
		change := lifecycleChange{state: "Running"}
		for _, f := range fields[1:] {
			if id, ok := strings.CutPrefix(f, "placeId="); ok && validPlaceID(id) {
				change.place = id
			}
		}
		return change, true
	}
	return lifecycleChange{}, false
}

func validPlaceID(id string) bool {
	if id == "" || len(id) > 20 {
		return false
	}
	for _, c := range id {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// consoleText formats a console call's arguments the way DevTools shows
// them: a leading string's %s, %d, %i, %f, %o and %O take the next argument,
// %c drops one (it is CSS), and remaining arguments follow after spaces.
func consoleText(args []*runtime.RemoteObject) string {
	values := make([]string, 0, len(args))
	strs := make([]bool, 0, len(args))
	for _, a := range args {
		if a == nil {
			continue
		}
		var s string
		switch {
		case a.Type == runtime.RemoteObjectTypeString && json.Unmarshal(a.Value, &s) == nil:
		case a.Description != "":
			s = a.Description
		case a.UnserializableValue != "":
			s = string(a.UnserializableValue)
		default:
			s = string(a.Value)
		}
		values = append(values, s)
		strs = append(strs, a.Type == runtime.RemoteObjectTypeString)
	}
	if len(values) == 0 {
		return ""
	}
	rest := values[1:]
	var b strings.Builder
	if strs[0] {
		format := values[0]
		for i := 0; i < len(format); i++ {
			if format[i] != '%' || i+1 == len(format) {
				b.WriteByte(format[i])
				continue
			}
			verb := format[i+1]
			switch {
			case verb == '%':
				b.WriteByte('%')
			case strings.IndexByte("sdifoOc", verb) >= 0 && len(rest) > 0:
				if verb != 'c' {
					b.WriteString(rest[0])
				}
				rest = rest[1:]
			default:
				b.WriteByte('%')
				b.WriteByte(verb)
			}
			i++
		}
	} else {
		b.WriteString(values[0])
	}
	for _, v := range rest {
		b.WriteByte(' ')
		b.WriteString(v)
	}
	return b.String()
}

// isLifecycle reports whether a console line is a Web Play [LIFECYCLE] line.
func isLifecycle(text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), "[LIFECYCLE]")
}

// watchLifecycle sets the row state from [LIFECYCLE] console lines until ctx
// ends. Each place reported as rendering becomes the row's place, so
// teleports update it. If no lifecycle line arrives within noLifecycleAfter
// of the call, the session is marked ready anyway, so a client that stops
// printing these lines works the way brocli used to.
func (s Session) watchLifecycle(ctx, page context.Context, lines <-chan string, token, placeID string) {
	s.followLifecycle(ctx, page, lines, time.After(noLifecycleAfter), placeID, func(ctx context.Context, id string) (string, error) {
		return resolve.PlaceName(ctx, token, id)
	})
}

// followLifecycle applies lines until ctx ends or lines closes. fallback
// fires if no lifecycle line arrived first.
func (s Session) followLifecycle(ctx, page context.Context, lines <-chan string, fallback <-chan time.Time, placeID string, placeName func(context.Context, string) (string, error)) {
	var l lifecycle
	l.place = placeID
	seen := false
	var mu sync.Mutex // guards generation between the loop and lookups
	generation := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-fallback:
			fallback = nil
			if !seen {
				s.Out.Println("No [LIFECYCLE] lines from Roblox; treating the loaded page as ready.")
				s.Progress().Status("Running", page)
			}
		case line, ok := <-lines:
			if !ok {
				return
			}
			change, ok := l.step(line)
			if !ok {
				continue
			}
			mu.Lock()
			seen = true
			if change.place != "" {
				s.Out.Printf("Roblox: in game, place %s\n", change.place)
			} else {
				s.Out.Printf("Roblox: %s\n", lifecycleMessage(change.state))
			}
			s.Progress().Status(change.state, page)
			if change.place != "" && change.place != l.place {
				l.place = change.place
				s.Progress().SetPlace(change.place, "")
				// A slow lookup must not rename a place the session has left.
				generation++
				go func(id string, gen int) {
					lookup, cancel := context.WithTimeout(ctx, 15*time.Second)
					defer cancel()
					name, err := placeName(lookup, id)
					mu.Lock()
					defer mu.Unlock()
					if err == nil && gen == generation {
						s.Out.Printf("Now in place %q (%s)\n", name, id)
						s.Progress().SetPlace(id, name)
					}
				}(change.place, generation)
			}
			mu.Unlock()
		}
	}
}

func lifecycleMessage(state string) string {
	switch state {
	case StateJoining:
		return "joining game"
	case StateJoined:
		return "joined game, loading"
	case StateTeleporting:
		return "teleporting"
	}
	return "game ready"
}
