package goredis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"go.uber.org/zap"
)

// dataField is the stream entry field that holds the JSON payload.
const dataField = "data"

// ProduceOption customises Produce.
type ProduceOption func(*redis.XAddArgs)

// WithMaxLen trims the stream to about n entries (approximate trimming is
// much cheaper than exact). Without it a stream grows until trimmed elsewhere.
func WithMaxLen(n int64) ProduceOption {
	return func(a *redis.XAddArgs) {
		a.MaxLen = n
		a.Approx = true
	}
}

func (r *rds) Produce(ctx context.Context, stream string, value any, opts ...ProduceOption) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("goredis: encode message for %s: %w", stream, err)
	}
	args := &redis.XAddArgs{Stream: r.Key(stream), Values: []any{dataField, data}}
	for _, o := range opts {
		o(args)
	}
	r.debugOp(ctx, "XADD", zap.String("stream", args.Stream))
	return r.rdb.XAdd(ctx, args).Result()
}

// StreamMessage is one stream entry handed to a StreamHandler.
type StreamMessage struct {
	ID     string
	Stream string // without KeyPrefix
	// Data is the JSON payload written by Produce. For entries written by
	// other producers without a "data" field it is all fields as a JSON object.
	Data   []byte
	Values map[string]any
	// Deliveries counts attempts, starting at 1.
	Deliveries int64
}

// Decode unmarshals Data into v.
func (m StreamMessage) Decode(v any) error { return json.Unmarshal(m.Data, v) }

// StreamHandler processes a message. Returning nil acknowledges it; an error
// or panic leaves it pending so it is retried after RetryAfter.
type StreamHandler func(ctx context.Context, msg StreamMessage) error

// ConsumerConfig configures Consume. Only Stream and Group are required.
type ConsumerConfig struct {
	Stream string
	Group  string
	// Consumer names this process in the group. Default: hostname-pid.
	Consumer string
	// Concurrency is the number of workers, each a separate consumer. Default 1.
	Concurrency int
	// BatchSize is how many entries a worker reads at a time. Default 10.
	BatchSize int64
	// Block is how long a read waits for new entries. Shutdown can take up
	// to this long. Default 2s.
	Block time.Duration
	// RetryAfter is how long a failed or abandoned (worker crashed) message
	// stays pending before another attempt. Default 30s.
	RetryAfter time.Duration
	// MaxDeliveries is the attempt limit before a message moves to
	// DeadLetterStream. Default 5; negative retries forever.
	MaxDeliveries int64
	// DeadLetterStream receives messages that ran out of attempts.
	// Default Stream + ":dead".
	DeadLetterStream string
	// StartID is where a new group starts: "0" (default) includes entries
	// already in the stream, "$" only new ones.
	StartID string
}

func (c ConsumerConfig) withDefaults() (ConsumerConfig, error) {
	if c.Stream == "" || c.Group == "" {
		return c, errors.New("goredis: consumer needs Stream and Group")
	}
	if c.Consumer == "" {
		host, _ := os.Hostname()
		c.Consumer = host + "-" + strconv.Itoa(os.Getpid())
	}
	c.Concurrency = max(c.Concurrency, 1)
	if c.BatchSize <= 0 {
		c.BatchSize = 10
	}
	if c.Block <= 0 {
		c.Block = 2 * time.Second
	}
	if c.RetryAfter <= 0 {
		c.RetryAfter = 30 * time.Second
	}
	if c.MaxDeliveries == 0 {
		c.MaxDeliveries = 5
	}
	if c.DeadLetterStream == "" {
		c.DeadLetterStream = c.Stream + ":dead"
	}
	if c.StartID == "" {
		c.StartID = "0"
	}
	return c, nil
}

type consumer struct {
	r       *rds
	cfg     ConsumerConfig
	stream  string // full key
	dead    string // full key
	handler StreamHandler
}

// Consume creates the group if needed and runs cfg.Concurrency workers until
// ctx is done, then returns nil once they have finished their current message.
// Delivery is at least once: make handlers idempotent (see Idempotent).
func (r *rds) Consume(ctx context.Context, cfg ConsumerConfig, handler StreamHandler) error {
	cfg, err := cfg.withDefaults()
	if err != nil {
		return err
	}
	c := &consumer{r: r, cfg: cfg, stream: r.Key(cfg.Stream), dead: r.Key(cfg.DeadLetterStream), handler: handler}
	if err := c.ensureGroup(ctx); err != nil {
		return err
	}
	r.logger(ctx).Info("consuming stream", zap.String("stream", c.stream), zap.String("group", cfg.Group), zap.Int("workers", cfg.Concurrency))

	var wg sync.WaitGroup
	for i := range cfg.Concurrency {
		name := cfg.Consumer
		if cfg.Concurrency > 1 {
			name = fmt.Sprintf("%s-%d", cfg.Consumer, i)
		}
		wg.Go(func() { c.work(ctx, name) })
	}
	wg.Wait()
	return nil
}

func (c *consumer) ensureGroup(ctx context.Context) error {
	err := c.r.rdb.XGroupCreateMkStream(ctx, c.stream, c.cfg.Group, c.cfg.StartID).Err()
	if err != nil && !strings.HasPrefix(err.Error(), "BUSYGROUP") {
		return fmt.Errorf("goredis: create group %s on %s: %w", c.cfg.Group, c.stream, err)
	}
	return nil
}

func (c *consumer) work(ctx context.Context, name string) {
	var lastReclaim time.Time
	for ctx.Err() == nil {
		if time.Since(lastReclaim) >= c.cfg.RetryAfter/2 {
			c.reclaim(ctx, name)
			lastReclaim = time.Now()
		}

		res, err := c.r.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
			Group:    c.cfg.Group,
			Consumer: name,
			Streams:  []string{c.stream, ">"},
			Count:    c.cfg.BatchSize,
			Block:    c.cfg.Block,
		}).Result()
		if errors.Is(err, redis.Nil) {
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			c.r.logger(ctx).Error("read stream failed", zap.String("stream", c.stream), zap.Error(err))
			if strings.HasPrefix(err.Error(), "NOGROUP") { // stream or group was deleted
				_ = c.ensureGroup(ctx)
			}
			sleep(ctx, time.Second)
			continue
		}
		for _, s := range res {
			for _, m := range s.Messages {
				c.process(ctx, m, 1)
			}
		}
	}
}

// reclaim takes over messages pending longer than RetryAfter (failed, or left
// by a crashed worker). XCLAIM's min-idle check means only one worker wins each.
func (c *consumer) reclaim(ctx context.Context, name string) {
	pending, err := c.r.rdb.XPendingExt(ctx, &redis.XPendingExtArgs{
		Stream: c.stream,
		Group:  c.cfg.Group,
		Idle:   c.cfg.RetryAfter,
		Start:  "-",
		End:    "+",
		Count:  c.cfg.BatchSize,
	}).Result()
	if err != nil || len(pending) == 0 {
		if err != nil && ctx.Err() == nil {
			c.r.logger(ctx).Error("list pending failed", zap.String("stream", c.stream), zap.Error(err))
		}
		return
	}
	ids := make([]string, len(pending))
	counts := make(map[string]int64, len(pending))
	for i, p := range pending {
		ids[i] = p.ID
		counts[p.ID] = p.RetryCount
	}
	msgs, err := c.r.rdb.XClaim(ctx, &redis.XClaimArgs{
		Stream:   c.stream,
		Group:    c.cfg.Group,
		Consumer: name,
		MinIdle:  c.cfg.RetryAfter,
		Messages: ids,
	}).Result()
	if err != nil {
		if ctx.Err() == nil {
			c.r.logger(ctx).Error("claim pending failed", zap.String("stream", c.stream), zap.Error(err))
		}
		return
	}
	for _, m := range msgs {
		if m.Values == nil { // entry was trimmed away; nothing left to process
			c.ack(ctx, m.ID)
			continue
		}
		d := counts[m.ID] + 1
		if c.cfg.MaxDeliveries > 0 && d > c.cfg.MaxDeliveries {
			c.deadLetter(ctx, m, d-1, "exceeded max deliveries")
			continue
		}
		c.process(ctx, m, d)
	}
}

func (c *consumer) process(ctx context.Context, m redis.XMessage, deliveries int64) {
	msg := StreamMessage{
		ID:         m.ID,
		Stream:     c.cfg.Stream,
		Data:       payload(m.Values),
		Values:     m.Values,
		Deliveries: deliveries,
	}
	err := safeCall(func() error { return c.handler(ctx, msg) })
	if err == nil {
		c.ack(ctx, m.ID)
		return
	}
	if c.cfg.MaxDeliveries > 0 && deliveries >= c.cfg.MaxDeliveries {
		c.r.logger(ctx).Error("message failed, giving up", zap.String("id", m.ID), zap.String("stream", c.stream), zap.Int64("attempt", int64(deliveries)), zap.Error(err))
		c.deadLetter(ctx, m, deliveries, err.Error())
		return
	}
	c.r.logger(ctx).Warn("message failed, will retry", zap.String("id", m.ID), zap.String("stream", c.stream), zap.Int64("attempt", int64(deliveries)), zap.Duration("retryAfter", c.cfg.RetryAfter), zap.Error(err))
}

func (c *consumer) ack(ctx context.Context, id string) {
	if err := c.r.rdb.XAck(context.WithoutCancel(ctx), c.stream, c.cfg.Group, id).Err(); err != nil {
		c.r.logger(ctx).Error("ack failed", zap.String("id", id), zap.String("stream", c.stream), zap.Error(err))
	}
}

// deadLetter copies the entry to the dead-letter stream with why it failed,
// then acknowledges the original.
func (c *consumer) deadLetter(ctx context.Context, m redis.XMessage, deliveries int64, reason string) {
	values := make(map[string]any, len(m.Values)+4)
	for k, v := range m.Values {
		values[k] = v
	}
	values["source_stream"] = c.stream
	values["source_id"] = m.ID
	values["deliveries"] = deliveries
	values["error"] = reason
	if err := c.r.rdb.XAdd(context.WithoutCancel(ctx), &redis.XAddArgs{Stream: c.dead, Values: values}).Err(); err != nil {
		c.r.logger(ctx).Error("dead-letter failed", zap.String("id", m.ID), zap.String("deadStream", c.dead), zap.Error(err))
		return // leave it pending rather than lose it
	}
	c.ack(ctx, m.ID)
}

func payload(values map[string]any) []byte {
	if s, ok := values[dataField].(string); ok {
		return []byte(s)
	}
	b, _ := json.Marshal(values)
	return b
}

func sleep(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}
