package gopostgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/the-lanky/go-utils/v3/gologger"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	"gorm.io/gorm"
)

func TestGormLoggerLevels(t *testing.T) {
	sql := func() (string, int64) { return "SELECT 1", 1 }
	cases := []struct {
		name      string
		logAll    bool
		elapsed   time.Duration
		err       error
		wantMsg   string
		wantLevel zapcore.Level
	}{
		{"fast query hidden", false, time.Millisecond, nil, "", 0},
		{"fast query logged when enabled", true, time.Millisecond, nil, "query", zapcore.InfoLevel},
		{"slow query", false, 3 * time.Second, nil, "slow query", zapcore.WarnLevel},
		{"error", false, time.Millisecond, errors.New("boom"), "query failed", zapcore.ErrorLevel},
		{"record not found hidden", false, time.Millisecond, gorm.ErrRecordNotFound, "", 0},
	}
	for _, c := range cases {
		core, logs := observer.New(zapcore.DebugLevel)
		l := newGormLogger(GoPostgresConfiguration{EnableQueryLogging: c.logAll}, zap.New(core))
		l.Trace(context.Background(), time.Now().Add(-c.elapsed), sql, c.err)

		entries := logs.All()
		if c.wantMsg == "" {
			if len(entries) != 0 {
				t.Errorf("%s: want no log, got %q", c.name, entries[0].Message)
			}
			continue
		}
		if len(entries) != 1 || entries[0].Message != c.wantMsg || entries[0].Level != c.wantLevel {
			t.Errorf("%s: got %+v", c.name, entries)
			continue
		}
		f := entries[0].ContextMap()
		if f["sql"] != "SELECT 1" || f["rows"] != int64(1) || f["source"] != "gorm" {
			t.Errorf("%s: fields %v", c.name, f)
		}
	}
}

func TestGormLoggerUsesContextFields(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	l := newGormLogger(GoPostgresConfiguration{EnableQueryLogging: true}, zap.New(core))

	ctx := gologger.WithFields(context.Background(), zap.String("requestId", "r1"))
	l.Trace(ctx, time.Now(), func() (string, int64) { return "SELECT 1", 1 }, nil)

	if logs.Len() != 1 || logs.All()[0].ContextMap()["requestId"] != "r1" {
		t.Fatalf("entries = %v", logs.All())
	}
}
