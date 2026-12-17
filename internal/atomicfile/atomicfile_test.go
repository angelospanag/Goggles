package atomicfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteLeavesOnlyTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "state.json")
	for _, want := range []string{`{"a": 1}`, `{}`} {
		if err := Write(path, []byte(want)); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Fatalf("read %q, %v", got, err)
		}
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("left behind %v", entries)
	}
}
