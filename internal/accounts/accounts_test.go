package accounts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func saveFixture(t *testing.T, dir, name, data string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGroupFiles(t *testing.T) {
	dir := t.TempDir()
	saveFixture(t, dir, "one.token", "\ufeffsecret-one\r\n")
	other := saveFixture(t, t.TempDir(), "two accounts.token", "secret-two")
	list := saveFixture(t, dir, "all.tokens", "\ufeff# group\r\n\none.token\n"+other+"\n./one.token\n")
	found, err := Load(list)
	if err != nil || len(found) != 2 || found[0].Token != "secret-one" || found[1].Token != "secret-two" || found[0].Line != 3 {
		t.Fatal("bad group", err)
	}
	saveFixture(t, dir, "bad.token", "first\nsecond")
	for _, data := range []string{"", "secret-value", "all.tokens", "missing.token", "bad.token", "one.token\nsecret-value"} {
		path := saveFixture(t, dir, "bad.tokens", data)
		if got, err := Load(path); err == nil || len(got) > 0 || strings.Contains(err.Error(), "secret-value") {
			t.Fatal("invalid group was accepted or leaked a token")
		}
	}
}
