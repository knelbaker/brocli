package actions

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDir(t *testing.T) {
	dir := t.TempDir()
	for name, data := range map[string]string{"b.js": `press("b")`, "a.js": "\ufeffpress(\"a\")", "notes.txt": "x"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "sub.js"), 0700); err != nil {
		t.Fatal(err)
	}
	list, errs := LoadDir(dir)
	if len(list) != 2 || list[0] != (Script{"a", `press("a")`}) || list[1].Name != "b" || errs != nil {
		t.Fatalf("list %+v errs %v", list, errs)
	}
	if list, errs := LoadDir(filepath.Join(dir, "missing")); list != nil || errs != nil {
		t.Fatal("missing directory should be empty")
	}
}
