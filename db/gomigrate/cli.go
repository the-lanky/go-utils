package gomigrate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/golang-migrate/migrate/v4"
)

const cliUsage = "expected up [n], down [n|all --yes], to <v>, status, version, force <v>, seed [status], or create <name> [--seed]"

// RunCLI runs a migrate command with args after the migrate subcommand.
// Status, version and created file names are written to stdout.
func RunCLI(ctx context.Context, m *Migrator, args []string) error {
	return runCLI(ctx, m, args, os.Stdout)
}

func runCLI(ctx context.Context, m *Migrator, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("gomigrate: " + cliUsage)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	switch args[0] {
	case "up", "down":
		return runDirection(ctx, m, args[0], args[1:])
	case "to", "force":
		return runVersionChange(ctx, m, args[0], args[1:])
	case "status", "version":
		if len(args) != 1 {
			return fmt.Errorf("gomigrate: %s takes no arguments", args[0])
		}
		status, err := m.Status(ctx)
		if err != nil {
			return err
		}
		if args[0] == "version" {
			_, err = fmt.Fprintln(out, status.Version)
			return err
		}
		return printStatus(out, status)
	case "seed":
		if len(args) == 1 {
			return m.Seed(ctx)
		}
		if len(args) != 2 || args[1] != "status" {
			return errors.New("gomigrate: expected seed [status]")
		}
		status, err := m.SeedStatus(ctx)
		if err != nil {
			return err
		}
		return printStatus(out, status)
	case "create":
		return m.create(args[1:], out)
	default:
		return fmt.Errorf("gomigrate: unknown command %q, %s", args[0], cliUsage)
	}
}

func runDirection(ctx context.Context, m *Migrator, direction string, args []string) error {
	if len(args) == 0 {
		if direction == "up" {
			return m.Up(ctx)
		}
		return m.Down(ctx)
	}
	if direction == "down" && args[0] == "all" {
		if len(args) != 2 || args[1] != "--yes" {
			return errors.New("gomigrate: down all requires --yes")
		}
		return m.change(ctx, m.opts.dir, m.opts.table, (*migrate.Migrate).Down)
	}
	if len(args) != 1 {
		return fmt.Errorf("gomigrate: expected %s [n]", direction)
	}
	n, err := strconv.Atoi(args[0])
	if err != nil || n <= 0 {
		return fmt.Errorf("gomigrate: %s requires a positive step count", direction)
	}
	if direction == "down" {
		n = -n
	}
	return m.Steps(ctx, n)
}

func runVersionChange(ctx context.Context, m *Migrator, command string, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("gomigrate: expected %s <version>", command)
	}
	version, err := strconv.Atoi(args[0])
	if err != nil || version < -1 || (command == "to" && version < 0) {
		return fmt.Errorf("gomigrate: invalid %s version %q", command, args[0])
	}
	if command == "force" {
		return m.Force(ctx, version)
	}
	return m.To(ctx, uint(version))
}

func printStatus(out io.Writer, status Status) error {
	_, err := fmt.Fprintf(out, "version=%d dirty=%t\n", status.Version, status.Dirty)
	return err
}

func (m *Migrator) create(args []string, out io.Writer) error {
	if len(args) == 0 || len(args) > 2 || (len(args) == 2 && args[1] != "--seed") {
		return errors.New("gomigrate: expected create <name> [--seed]")
	}
	if !namePattern.MatchString(args[0]) {
		return fmt.Errorf("gomigrate: invalid migration name %q", args[0])
	}
	dir := m.opts.dir
	if len(args) == 2 {
		var err error
		dir, err = m.seedPath(nil)
		if err != nil {
			return err
		}
	}
	up, down, err := createFiles(filepath.FromSlash(dir), args[0], time.Now())
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, up, down)
	return err
}

func createFiles(dir, name string, now time.Time) (up, down string, err error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", "", err
	}
	version := now.UTC().Format("20060102150405")
	lock := filepath.Join(dir, ".gomigrate-"+version)
	if err := os.Mkdir(lock, 0700); err != nil {
		return "", "", err
	}
	defer func() { err = errors.Join(err, os.Remove(lock)) }()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", "", err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), version+"_") && strings.HasSuffix(entry.Name(), ".sql") {
			return "", "", fmt.Errorf("gomigrate: migration version %s already exists", version)
		}
	}
	base := filepath.Join(dir, version+"_"+name)
	up, down = base+".up.sql", base+".down.sql"
	if err := createEmpty(up); err != nil {
		return "", "", err
	}
	if err := createEmpty(down); err != nil {
		return "", "", errors.Join(err, os.Remove(up))
	}
	return up, down, nil
}

func createEmpty(name string) error {
	f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return errors.Join(err, os.Remove(name))
	}
	return nil
}
