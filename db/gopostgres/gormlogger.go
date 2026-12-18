package gopostgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/the-lanky/go-utils/v3/gologger"

	"go.uber.org/zap"
	"gorm.io/gorm"
	grmlog "gorm.io/gorm/logger"
)

// zapGormLogger sends GORM's logs to a zap logger, with the SQL, row
// count and elapsed time as fields.
type zapGormLogger struct {
	log           *zap.Logger
	level         grmlog.LogLevel
	slowThreshold time.Duration
}

func newGormLogger(c GoPostgresConfiguration, log *zap.Logger) grmlog.Interface {
	level := grmlog.Warn // slow queries and errors
	if c.EnableQueryLogging {
		level = grmlog.Info // every query
	}
	return &zapGormLogger{
		// The caller would only ever be GORM internals, so leave it out.
		log:           log.WithOptions(zap.WithCaller(false)).With(zap.String("source", "gorm")),
		level:         level,
		slowThreshold: orDefault(c.SlowSqlThreshold, defaultSlowThreshold),
	}
}

func (l *zapGormLogger) LogMode(level grmlog.LogLevel) grmlog.Interface {
	c := *l
	c.level = level
	return &c
}

func (l *zapGormLogger) Info(ctx context.Context, msg string, args ...any) {
	if l.level >= grmlog.Info {
		gologger.FromContext(ctx, l.log).Info(fmt.Sprintf(msg, args...))
	}
}

func (l *zapGormLogger) Warn(ctx context.Context, msg string, args ...any) {
	if l.level >= grmlog.Warn {
		gologger.FromContext(ctx, l.log).Warn(fmt.Sprintf(msg, args...))
	}
}

func (l *zapGormLogger) Error(ctx context.Context, msg string, args ...any) {
	if l.level >= grmlog.Error {
		gologger.FromContext(ctx, l.log).Error(fmt.Sprintf(msg, args...))
	}
}

func (l *zapGormLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	if l.level <= grmlog.Silent {
		return
	}
	elapsed := time.Since(begin)
	isErr := err != nil && !errors.Is(err, gorm.ErrRecordNotFound)
	isSlow := l.slowThreshold > 0 && elapsed > l.slowThreshold

	switch {
	case isErr && l.level >= grmlog.Error:
		sql, rows := fc()
		gologger.FromContext(ctx, l.log).Error("query failed", queryFields(sql, rows, elapsed, zap.Error(err))...)
	case isSlow && l.level >= grmlog.Warn:
		sql, rows := fc()
		gologger.FromContext(ctx, l.log).Warn("slow query", queryFields(sql, rows, elapsed, zap.Duration("threshold", l.slowThreshold))...)
	case l.level >= grmlog.Info:
		sql, rows := fc()
		gologger.FromContext(ctx, l.log).Info("query", queryFields(sql, rows, elapsed)...)
	}
}

func queryFields(sql string, rows int64, elapsed time.Duration, extra ...zap.Field) []zap.Field {
	fields := []zap.Field{zap.String("sql", sql), zap.Duration("elapsed", elapsed)}
	if rows >= 0 { // GORM passes -1 when the row count is unknown
		fields = append(fields, zap.Int64("rows", rows))
	}
	return append(fields, extra...)
}
