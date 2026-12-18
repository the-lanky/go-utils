package gologger

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDailyFileSwitchesAtMidnight(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 18, 23, 59, 59, 0, time.Local)
	d := newDailyFile(dir, func() time.Time { return now })

	if _, err := d.Write([]byte("monday\n")); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Second)
	if _, err := d.Write([]byte("tuesday\n")); err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]string{
		"app-2026-12-18.log": "monday\n",
		"app-2026-12-19.log": "tuesday\n",
	} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", name, got, err, want)
		}
	}
}

func TestDailyFileRemovesOldFiles(t *testing.T) {
	dir := t.TempDir()
	keep := []string{"app-2026-11-25.log", "app-2026-12-17.log", "other.log"}
	drop := []string{"app-2026-11-01.log", "app-2026-11-01-2026-11-01T10-00-00.000.log.gz"}
	for _, n := range append(keep, drop...) {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.Local)
	d := newDailyFile(dir, func() time.Time { return now })
	if _, err := d.Write([]byte("x\n")); err != nil {
		t.Fatal(err)
	}

	for _, n := range keep {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Errorf("%s must be kept: %v", n, err)
		}
	}
	for _, n := range drop {
		if _, err := os.Stat(filepath.Join(dir, n)); !os.IsNotExist(err) {
			t.Errorf("%s must be removed", n)
		}
	}
}
