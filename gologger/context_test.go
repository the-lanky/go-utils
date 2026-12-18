package gologger

import (
	"context"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

func TestFromContext(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	base := zap.New(core)

	if FromContext(context.Background(), base) != base {
		t.Fatal("no fields in ctx: must return base itself")
	}

	ctx := WithFields(context.Background(), zap.String("requestId", "r1"))
	ctx = WithFields(ctx, zap.String("tenant", "t1"))
	FromContext(ctx, base).Info("hi")

	got := logs.All()[0].ContextMap()
	if got["requestId"] != "r1" || got["tenant"] != "t1" {
		t.Fatalf("fields = %v", got)
	}
}

func TestWithFieldsDoesNotShareParentSlice(t *testing.T) {
	core, logs := observer.New(zapcore.DebugLevel)
	base := zap.New(core)

	parent := WithFields(context.Background(), zap.String("requestId", "r1"))
	a := WithFields(parent, zap.String("branch", "a"))
	_ = WithFields(parent, zap.String("branch", "b"))
	FromContext(a, base).Info("hi")

	if got := logs.All()[0].ContextMap()["branch"]; got != "a" {
		t.Fatalf("branch = %v, want a", got)
	}
}

func TestCtxUsesGlobal(t *testing.T) {
	keepGlobal(t)
	core, logs := observer.New(zapcore.DebugLevel)
	Logger = zap.New(core)

	Ctx(WithFields(context.Background(), zap.String("requestId", "r1"))).Info("hi")
	if logs.Len() != 1 || logs.All()[0].ContextMap()["requestId"] != "r1" {
		t.Fatalf("entries = %v", logs.All())
	}

	Logger = nil
	Ctx(context.Background()).Info("no global: no-op, no panic")
}
