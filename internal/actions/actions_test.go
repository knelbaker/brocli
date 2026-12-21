package actions

import (
	"os"
	"path/filepath"
	"strings"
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

func TestLoadDirSize(t *testing.T) {
	dir := t.TempDir()
	bundle := "// " + strings.Repeat("x", 4<<20) + "\npress(\"a\")"
	for name, data := range map[string]string{"bundle.js": bundle, "huge.js": strings.Repeat(" ", maxSize+1)} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	list, errs := LoadDir(dir)
	if len(list) != 1 || list[0].Name != "bundle" || list[0].Source != bundle {
		t.Fatalf("a script of a few MiB should load, got %d scripts", len(list))
	}
	if len(errs) != 1 || errs[0].Error() != "huge: cannot read or larger than 16 MiB" {
		t.Fatalf("errs %v", errs)
	}
}
