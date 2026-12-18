package gologger

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gopkg.in/natefinch/lumberjack.v2"
)

const (
	dateLayout    = "2006-01-02"
	maxFileSizeMB = 10
	maxBackups    = 3
	maxAgeDays    = 28
)

// dailyFile writes to <dir>/app-YYYY-MM-DD.log and moves to a new file
// when the date changes. Within a day, lumberjack splits the file at
// maxFileSizeMB. Dated files older than maxAgeDays are deleted.
type dailyFile struct {
	mu   sync.Mutex
	dir  string
	now  func() time.Time
	date string
	lj   *lumberjack.Logger
}

func newDailyFile(dir string, now func() time.Time) *dailyFile {
	return &dailyFile{dir: dir, now: now}
}

func (d *dailyFile) Write(p []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()

	now := d.now()
	if date := now.Format(dateLayout); d.lj == nil || date != d.date {
		if d.lj != nil {
			_ = d.lj.Close()
		}
		d.date = date
		d.lj = &lumberjack.Logger{
			Filename:   filepath.Join(d.dir, fmt.Sprintf("%s-%s.log", logsFileName, date)),
			MaxSize:    maxFileSizeMB,
			MaxBackups: maxBackups,
			MaxAge:     maxAgeDays,
			Compress:   true,
		}
		d.removeOld(now)
	}
	return d.lj.Write(p)
}

// Sync is a no-op: lumberjack writes straight to the file.
func (d *dailyFile) Sync() error { return nil }

// removeOld deletes app-YYYY-MM-DD.log files and their backups whose date is
// more than maxAgeDays before now. lumberjack's own MaxAge only covers
// backups of the current file name.
func (d *dailyFile) removeOld(now time.Time) {
	matches, err := filepath.Glob(filepath.Join(d.dir, logsFileName+"-*.log*"))
	if err != nil {
		return
	}
	cutoff := now.AddDate(0, 0, -maxAgeDays)
	prefix := logsFileName + "-"
	for _, m := range matches {
		name := strings.TrimPrefix(filepath.Base(m), prefix)
		if len(name) < len(dateLayout) {
			continue
		}
		day, err := time.ParseInLocation(dateLayout, name[:len(dateLayout)], now.Location())
		if err != nil {
			continue
		}
		if day.Before(cutoff) {
			_ = os.Remove(m)
		}
	}
}

var (
	logFilesMu sync.Mutex
	logFiles   = make(map[string]*dailyFile)
)

// sharedLogFile returns one dailyFile per directory, so several loggers
// writing to the same directory do not rotate its files independently.
func sharedLogFile(dir string) *dailyFile {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	logFilesMu.Lock()
	defer logFilesMu.Unlock()
	if lf, ok := logFiles[dir]; ok {
		return lf
	}
	lf := newDailyFile(dir, time.Now)
	logFiles[dir] = lf
	return lf
}
