package actions

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	a, err := Parse("farm", strings.NewReader(`# comment
press space E
hold w 1.5s   # walk forward

down Shift
click
click 0.25 0.8 right
click 150px 150PX
up shift
wait 500ms
type hello #world
`))
	if err != nil {
		t.Fatal(err)
	}
	want := []Step{
		{Kind: Press, Key: "space"},
		{Kind: Press, Key: "e"},
		{Kind: Down, Key: "w"}, {Kind: Wait, Duration: 1500 * time.Millisecond}, {Kind: Up, Key: "w"},
		{Kind: Down, Key: "shift"},
		{Kind: Click, X: 0.5, Y: 0.5, Button: "left"},
		{Kind: Click, X: 0.25, Y: 0.8, Button: "right"},
		{Kind: Click, X: 150, Y: 150, Pixels: true, Button: "left"},
		{Kind: Up, Key: "shift"},
		{Kind: Wait, Duration: 500 * time.Millisecond},
		{Kind: Type, Text: "hello #world"},
	}
	if a.Name != "farm" || !slices.Equal(a.Steps, want) {
		t.Fatalf("got %+v", a)
	}
}

func TestParseErrors(t *testing.T) {
	for _, src := range []string{
		"",
		"# only a comment",
		"jump",
		"press",
		"press secret-key",
		"hold w",
		"hold w forever",
		"wait 11m",
		"wait -1s",
		"up w",
		"click 2 0.5",
		"click 0.5",
		"click 150px 0.5",
		"click -1px 5px",
		"click 20000px 5px",
		"type",
		"type a\tb",
		strings.Repeat("press a\n", MaxSteps+1),
	} {
		if _, err := Parse("bad", strings.NewReader(src)); err == nil {
			t.Errorf("accepted %.40q", src)
		} else if strings.Contains(err.Error(), "secret-key") {
			t.Errorf("error echoes input: %v", err)
		}
	}
}

func TestLoadDir(t *testing.T) {
	dir := t.TempDir()
	for name, data := range map[string]string{"b.action": "press b", "a.action": "press a", "bad.action": "fly", "notes.txt": "press c"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	list, errs := LoadDir(dir)
	if len(list) != 2 || list[0].Name != "a" || list[1].Name != "b" || len(errs) != 1 {
		t.Fatalf("list %+v errs %v", list, errs)
	}
	if list, errs := LoadDir(filepath.Join(dir, "missing")); list != nil || errs != nil {
		t.Fatal("missing directory should be empty")
	}
}
