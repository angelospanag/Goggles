package jsonfile

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestWriteThenRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "state.json")
	if err := Write(path, map[string]int{"a": 1}); err != nil {
		t.Fatal(err)
	}
	var got map[string]int
	if err := Read(path, &got); err != nil || got["a"] != 1 {
		t.Fatalf("read %v, %v", got, err)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("left behind %v", entries)
	}
}

func TestReadingAMissingFileIsNotExist(t *testing.T) {
	var v any
	if err := Read(filepath.Join(t.TempDir(), "none.json"), &v); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("err %v", err)
	}
}
