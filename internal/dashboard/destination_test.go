package dashboard

import (
	"strings"
	"testing"
)

func TestDestinationPrompt(t *testing.T) {
	p := &destinationPrompt{}
	typeKeys := func(keys string) {
		for _, key := range []byte(keys) {
			if p.key(key) {
				t.Fatal("unexpected launch")
			}
		}
	}
	if p.key('\n') || p.message == "" {
		t.Fatal("accepted empty place ID")
	}
	typeKeys("123")
	if !p.key('\n') {
		t.Fatal("rejected place ID")
	}
	typeKeys("\x1b[C")
	if p.mode != playerMode || !p.key('\n') {
		t.Fatal("right arrow did not select player")
	}
	typeKeys("\t")
	if p.key('\n') {
		t.Fatal("accepted empty username")
	}
	typeKeys("q_CD42x\x7f")
	if !p.key('\n') || !strings.Contains(p.view(56, 10), "Enter Username: q_CD42_") {
		t.Fatal("username input failed")
	}
	typeKeys("\x1bOD")
	if p.mode != playerMode || p.id != "123" {
		t.Fatal("left arrow lost numeric input")
	}
	typeKeys("\x1b[D\x1b[D")
	if p.mode != usernameMode || p.username != "q_CD42" {
		t.Fatal("left wrap lost username")
	}
}
