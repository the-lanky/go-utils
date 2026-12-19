package gomigrate

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"go.uber.org/zap"
)

func TestCLIRejectsInvalidArgumentsBeforeConnecting(t *testing.T) {
	for _, args := range [][]string{
		{}, {"unknown"}, {"up", "0"}, {"up", "-2"}, {"up", "1", "2"}, {"down", "all"},
		{"down", "all", "--yes", "extra"}, {"down", "-1"}, {"status", "extra"},
		{"version", "extra"}, {"force", "-2"}, {"force"}, {"to", "-1"}, {"to", "bad"},
		{"seed", "other"}, {"create"}, {"create", "../outside"}, {"create", "name", "--bad"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			if err := runCLI(context.Background(), new(Migrator), args, io.Discard); err == nil {
				t.Fatalf("accepted %v", args)
			}
		})
	}
}

func TestCLICreate(t *testing.T) {
	t.Chdir(t.TempDir())
	files := fstest.MapFS{"migrations": &fstest.MapFile{Mode: os.ModeDir}}
	m, err := New(new(sql.DB), files, zap.NewNop(), WithSeedEnv("dev"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		dir  string
	}{
		{[]string{"create", "orders"}, "migrations"},
		{[]string{"create", "sample", "--seed"}, filepath.Join("seeds", "dev")},
	} {
		var output bytes.Buffer
		if err := runCLI(context.Background(), m, tc.args, &output); err != nil {
			t.Fatal(err)
		}
		files := strings.Fields(output.String())
		if len(files) != 2 || filepath.Dir(files[0]) != tc.dir || filepath.Dir(files[1]) != tc.dir {
			t.Fatalf("unexpected paths %s", &output)
		}
		for _, file := range files {
			info, err := os.Stat(file)
			if err != nil || info.Size() != 0 {
				t.Fatalf("expected empty file %s: %v", file, err)
			}
		}
	}
}

func TestCreateUsesUTCAndRejectsDuplicateVersion(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2030, 2, 3, 4, 5, 6, 0, time.FixedZone("UTC+7", 7*3600))
	up, down, err := createFiles(dir, "first", now)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(up) != "20300202210506_first.up.sql" || filepath.Base(down) != "20300202210506_first.down.sql" {
		t.Fatalf("unexpected UTC migration paths %q and %q", up, down)
	}
	if _, _, err := createFiles(dir, "second", now); err == nil {
		t.Fatal("duplicate timestamp must fail")
	}
}
