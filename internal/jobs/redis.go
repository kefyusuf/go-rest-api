package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

// redisQueue uses one Redis 7+ standalone stream/consumer group and a
// delayed sorted set. Retried work is stored before the old receipt is
// acknowledged. Pending-entry recovery is intentionally not implemented:
// a crash or settlement failure can strand a receipt in the PEL.
// This is a best-effort educational profile, not at-least-once execution.
type redisQueue struct {
	client   *redis.Client
	stream   string
	group    string
	consumer string
	closed   atomic.Bool
}

// RedisConfig configures a redisQueue. Stream, Group, and Consumer
// have safe defaults; the caller usually does not need to set them.
type RedisConfig struct {
	Stream   string
	Group    string
	Consumer string
}

func NewRedisQueue(client *redis.Client, cfg RedisConfig) (*redisQueue, error) {
	if cfg.Stream == "" {
		cfg.Stream = "go-rest-api.jobs"
	}
	if cfg.Group == "" {
		cfg.Group = "go-rest-api"
	}
	if cfg.Consumer == "" {
		cfg.Consumer = "consumer-1"
	}
	q := &redisQueue{
		client:   client,
		stream:   cfg.Stream,
		group:    cfg.Group,
		consumer: cfg.Consumer,
	}
	// Ensure the consumer group exists. MKSTREAM creates the
	// stream if it does not already exist. BUSYGROUP is fine
	// (it means the group already exists, which is the common
	// case on a restart).
	if err := q.ensureGroup(context.Background()); err != nil {
		return nil, err
	}
	return q, nil
}

func (q *redisQueue) ensureGroup(ctx context.Context) error {
	rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	err := q.client.XGroupCreateMkStream(rctx, q.stream, q.group, "0").Err()
	if err != nil && !isGroupExists(err) {
		return fmt.Errorf("redis queue: create group: %w", err)
	}
	return nil
}

func isGroupExists(err error) bool {
	return err != nil && strings.Contains(err.Error(), "BUSYGROUP")
}

func (q *redisQueue) delayedKey() string { return q.stream + ":delayed" }

func (q *redisQueue) Enqueue(ctx context.Context, job Job) error {
	if q.closed.Load() {
		return ErrQueueClosed
	}
	if job.ID == "" {
		return errors.New("redis queue: job.ID is required")
	}
	if job.EnqueuedAt.IsZero() {
		job.EnqueuedAt = time.Now()
	}
	if job.RunAfter.IsZero() {
		job.RunAfter = job.EnqueuedAt
	}
	data, err := json.Marshal(job)
	if err != nil {
		return err
	}
	rctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if job.RunAfter.After(time.Now()) {
		return q.client.ZAdd(rctx, q.delayedKey(), redis.Z{Score: float64(job.RunAfter.UnixMilli()), Member: string(data)}).Err()
	}
	return q.client.XAdd(rctx, &redis.XAddArgs{Stream: q.stream, Values: map[string]any{"payload": string(data)}}).Err()
}

// Move eligible delayed jobs to the stream before removing them. Redis
// scripts serialize competing workers, but errors do not roll back writes.
var promoteDelayed = redis.NewScript(`
local due=redis.call('ZRANGEBYSCORE',KEYS[2],'-inf',ARGV[1],'LIMIT',0,100)
for _,payload in ipairs(due) do
    redis.call('XADD',KEYS[1],'*','payload',payload)
    redis.call('ZREM',KEYS[2],payload)
end
return #due
`)

func (q *redisQueue) Dequeue(ctx context.Context) (Job, bool, error) {
	if q.closed.Load() {
		return Job{}, false, ErrQueueClosed
	}
	rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := promoteDelayed.Run(rctx, q.client, []string{q.stream, q.delayedKey()}, time.Now().UnixMilli()).Err(); err != nil {
		return Job{}, false, err
	}
	res, err := q.client.XReadGroup(rctx, &redis.XReadGroupArgs{
		Group: q.group, Consumer: q.consumer, Streams: []string{q.stream, ">"}, Count: 1, Block: -1,
	}).Result()
	if errors.Is(err, redis.Nil) {
		return Job{}, false, nil
	}
	if err != nil {
		return Job{}, false, err
	}
	if len(res) == 0 || len(res[0].Messages) == 0 {
		return Job{}, false, nil
	}
	msg := res[0].Messages[0]
	job, err := jobFromMessage(msg.Values)
	if err != nil {
		_ = q.client.XAck(rctx, q.stream, q.group, msg.ID).Err()
		return Job{}, false, err
	}
	job.receipt = msg.ID
	// A legacy stream entry may have a future RunAfter. Defer it
	// without executing it or changing its attempt count.
	if job.RunAfter.After(time.Now()) {
		return Job{}, false, q.scheduleRetry(rctx, job)
	}
	return job, true, nil
}

func (q *redisQueue) Ack(ctx context.Context, job Job) error {
	if job.receipt == "" {
		return errors.New("redis queue: missing delivery receipt")
	}
	rctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	n, err := q.client.XAck(rctx, q.stream, q.group, job.receipt).Result()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("redis queue: receipt not pending")
	}
	return nil
}

// Validate the pending receipt, then persist retry before XACK. If the
// delayed write fails, the old receipt stays pending for operator recovery.
var storeRetry = redis.NewScript(`
local pending=redis.call('XPENDING',KEYS[1],ARGV[1],ARGV[2],ARGV[2],1)
if #pending ~= 1 then return redis.error_reply('receipt not pending') end
redis.call('ZADD',KEYS[2],ARGV[3],ARGV[4])
return redis.call('XACK',KEYS[1],ARGV[1],ARGV[2])
`)

func (q *redisQueue) scheduleRetry(ctx context.Context, job Job) error {
	if job.receipt == "" {
		return errors.New("redis queue: missing delivery receipt")
	}
	data, err := json.Marshal(job)
	if err != nil {
		return err
	}
	rctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return storeRetry.Run(rctx, q.client, []string{q.stream, q.delayedKey()}, q.group, job.receipt, job.RunAfter.UnixMilli()+1, string(data)).Err()
}

func (q *redisQueue) Nack(ctx context.Context, job Job, err error) error {
	if job.Attempts > job.MaxRetries {
		return errors.New("redis queue: exhausted retry budget; settle terminal job instead")
	}
	job.LastError = errString(err)
	job.RunAfter = time.Now().Add(backoff(job.Attempts))
	return q.scheduleRetry(ctx, job)
}

func (q *redisQueue) Len() int {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	// Read both counters in one server transaction. Do not count
	// historical acknowledged stream entries as outstanding work.
	pipe := q.client.TxPipeline()
	groups := pipe.XInfoGroups(ctx, q.stream)
	delayed := pipe.ZCard(ctx, q.delayedKey())
	if _, err := pipe.Exec(ctx); err != nil {
		return -1
	}
	for _, g := range groups.Val() {
		if g.Name == q.group && g.Lag >= 0 {
			return int(g.Lag + g.Pending + delayed.Val())
		}
	}
	return -1
}

func (q *redisQueue) Close() error { q.closed.Store(true); return nil }

func jobFromMessage(values map[string]any) (Job, error) {
	raw, _ := values["payload"].(string)
	if raw == "" {
		return Job{}, errors.New("redis queue: missing payload")
	}
	var job Job
	if err := json.Unmarshal([]byte(raw), &job); err != nil {
		return Job{}, fmt.Errorf("redis queue: unmarshal payload: %w", err)
	}
	if job.ID == "" {
		return Job{}, errors.New("redis queue: missing application ID")
	}
	return job, nil
}
