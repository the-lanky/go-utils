package gologger

import (
	"context"

	"go.uber.org/zap"
)

type fieldsKey struct{}
type requestIDKey struct{}

// WithRequestID adds an outbound request ID and a requestId log field to ctx.
func WithRequestID(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	ctx = context.WithValue(ctx, requestIDKey{}, id)
	return WithFields(ctx, zap.String("requestId", id))
}

// RequestID returns the request ID stored by WithRequestID.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// WithFields returns a copy of ctx that carries fields, added to any it
// already carries. Loggers taken from the context with FromContext or Ctx
// write these fields on every entry. gomiddleware.RequestID uses it to add
// requestId to c.Context().
func WithFields(ctx context.Context, fields ...zap.Field) context.Context {
	if len(fields) == 0 {
		return ctx
	}
	prev := contextFields(ctx)
	all := make([]zap.Field, 0, len(prev)+len(fields))
	all = append(all, prev...)
	all = append(all, fields...)
	return context.WithValue(ctx, fieldsKey{}, all)
}

// FromContext returns base with the fields stored in ctx by WithFields.
// When ctx carries no fields it returns base itself. A nil base means the
// global Logger, or a no-op logger when New has not been called.
func FromContext(ctx context.Context, base *zap.Logger) *zap.Logger {
	if base == nil {
		base = global()
	}
	if fields := contextFields(ctx); len(fields) > 0 {
		return base.With(fields...)
	}
	return base
}

// Ctx returns the global Logger with the fields stored in ctx, such as the
// request ID:
//
//	gologger.Ctx(c.Context()).Info("order created", zap.String("orderId", id))
func Ctx(ctx context.Context) *zap.Logger {
	return FromContext(ctx, nil)
}

// Named returns the global Logger (or a no-op logger when New has not been
// called) with name as its component. Names nest with dots: "orders.GoRedis".
func Named(name string) *zap.Logger {
	return global().Named(name)
}

func contextFields(ctx context.Context) []zap.Field {
	if ctx == nil {
		return nil
	}
	f, _ := ctx.Value(fieldsKey{}).([]zap.Field)
	return f
}

func global() *zap.Logger {
	if l := Logger; l != nil {
		return l
	}
	return zap.NewNop()
}
