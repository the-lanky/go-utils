package goredis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"go.uber.org/zap"
)

// Message is a Pub/Sub message. Channel has KeyPrefix removed.
type Message struct {
	Channel string
	Payload []byte
}

// Decode unmarshals the JSON payload into v.
func (m Message) Decode(v any) error { return json.Unmarshal(m.Payload, v) }

// MessageHandler handles a Pub/Sub message. A returned error or panic is logged;
// Pub/Sub has no redelivery.
type MessageHandler func(ctx context.Context, msg Message) error

func (r *rds) Publish(ctx context.Context, channel string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("goredis: encode message for %s: %w", channel, err)
	}
	r.debugOp(ctx, "PUBLISH", zap.String("channel", r.Key(channel)))
	return r.rdb.Publish(ctx, r.Key(channel), data).Err()
}

// Subscribe listens on channels until ctx is done, then returns nil.
//
// Pub/Sub is fire-and-forget: messages sent while no subscriber is connected
// are lost. Use it for signals every instance should see, such as dropping
// an in-memory cache; use Streams for work that must not be lost.
func (r *rds) Subscribe(ctx context.Context, handler MessageHandler, channels ...string) error {
	if len(channels) == 0 {
		return errors.New("goredis: subscribe needs at least one channel")
	}
	full := make([]string, len(channels))
	for i, c := range channels {
		full[i] = r.Key(c)
	}
	sub := r.rdb.Subscribe(ctx, full...)
	defer sub.Close()
	// Wait for the subscription to be confirmed so the caller knows it is live.
	if _, err := sub.Receive(ctx); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return fmt.Errorf("goredis: subscribe %v: %w", full, err)
	}
	r.logger(ctx).Info("subscribed", zap.Strings("channels", full))

	ch := sub.Channel()
	for {
		select {
		case <-ctx.Done():
			return nil
		case m, ok := <-ch:
			if !ok {
				return nil
			}
			msg := Message{Channel: strings.TrimPrefix(m.Channel, r.prefix), Payload: []byte(m.Payload)}
			if err := safeCall(func() error { return handler(ctx, msg) }); err != nil {
				r.logger(ctx).Error("handle message failed", zap.String("channel", m.Channel), zap.Error(err))
			}
		}
	}
}

// safeCall runs fn, turning a panic into an error.
func safeCall(fn func() error) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return fn()
}
