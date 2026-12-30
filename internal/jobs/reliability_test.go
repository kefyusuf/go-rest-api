package jobs_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kefyusuf/go-rest-api/internal/jobs"
)

func TestRegistryQueueContract(t *testing.T) {
	for _, backend := range []string{"memory", "redis"} {
		t.Run(backend, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var q jobs.Queue
			var dead jobs.DeadLetter = jobs.NewMemoryDeadLetter()
			if backend == "redis" {
				c := jobsRedisClient(t)
				t.Cleanup(func() { c.Close() })
				stream := "test-contract-" + time.Now().Format("150405.000000000")
				t.Cleanup(func() { c.Del(context.Background(), stream, stream+":delayed") })
				if err := c.Del(ctx, "go-rest-api.jobs.dlq").Err(); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { c.Del(context.Background(), "go-rest-api.jobs.dlq") })
				dead = jobs.NewRedisDeadLetter(c)
				var err error
				q, err = jobs.NewRedisQueue(c, jobs.RedisConfig{Stream: stream, Group: "test-group"})
				if err != nil {
					t.Fatal(err)
				}
			} else {
				q = jobs.NewMemoryQueue()
			}
			r := jobs.NewRegistry(q, dead, newTestLogger())
			calls := make(chan jobs.Job, 4)
			r.Register("fail", jobs.HandlerFunc(func(_ context.Context, j jobs.Job) error { calls <- j; return errors.New("permanent") }))
			r.Start(ctx, 1)
			defer r.Stop()
			// Old Redis workers quit after a two-second idle read.
			time.Sleep(2300 * time.Millisecond)
			started := time.Now()
			if err := q.Enqueue(ctx, jobs.Job{ID: "stable-job", Type: "fail", MaxRetries: 1}); err != nil {
				t.Fatal(err)
			}
			for i := 1; i <= 2; i++ {
				select {
				case j := <-calls:
					if j.ID != "stable-job" || j.Attempts != i {
						t.Fatalf("expected stable ID and attempt %d, got %+v", i, j)
					}
					if i == 2 && time.Since(started) < time.Second {
						t.Fatal("retry executed early")
					}
				case <-time.After(4 * time.Second):
					t.Fatal("worker stopped or retry lost")
				}
			}
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				entries := dead.List()
				if len(entries) == 1 && q.Len() == 0 {
					if entries[0].Job.Attempts != 2 || entries[0].Job.ID != "stable-job" {
						t.Fatalf("incorrect DLQ entry: %+v", entries)
					}
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
			t.Fatalf("terminal state not settled: depth=%d, dead=%d", q.Len(), len(dead.List()))
		})
	}
}

func TestRedisFailedRetryLeavesPendingReceipt(t *testing.T) {
	c := jobsRedisClient(t)
	defer c.Close()
	ctx := context.Background()
	stream := "test-requeue-" + time.Now().Format("150405.000000000")
	defer c.Del(ctx, stream, stream+":delayed")
	q, err := jobs.NewRedisQueue(c, jobs.RedisConfig{Stream: stream, Group: "test-group"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(ctx, jobs.Job{ID: "retry", Type: "t", MaxRetries: 2}); err != nil {
		t.Fatal(err)
	}
	j, ok, err := q.Dequeue(ctx)
	if err != nil || !ok {
		t.Fatalf("dequeue: %v %v", ok, err)
	}
	j.Attempts = 1
	// Fail the delayed write using a wrong key type; current receipt must not be acknowledged.
	if err := c.Set(ctx, stream+":delayed", "wrong-type", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if err := q.Nack(ctx, j, errors.New("handler failed")); err == nil {
		t.Fatal("expected retry storage error")
	}
	pending, err := c.XPending(ctx, stream, "test-group").Result()
	if err != nil || pending.Count != 1 {
		t.Fatalf("original receipt lost: %+v %v", pending, err)
	}
}

func TestMemoryQueueDoesNotBlockReadyJobBehindDelayedJob(t *testing.T) {
	q := jobs.NewMemoryQueue()
	defer q.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	if err := q.Enqueue(ctx, jobs.Job{ID: "future", RunAfter: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(ctx, jobs.Job{ID: "ready"}); err != nil {
		t.Fatal(err)
	}
	j, ok, err := q.Dequeue(ctx)
	if err != nil || !ok || j.ID != "ready" {
		t.Fatalf("ready job blocked: %+v %v %v", j, ok, err)
	}
}

func TestManagerReportsLiveWorkersAndDeadLetters(t *testing.T) {
	q := jobs.NewMemoryQueue()
	d := jobs.NewMemoryDeadLetter()
	r := jobs.NewRegistry(q, d, newTestLogger())
	r.Register("known", jobs.HandlerFunc(func(context.Context, jobs.Job) error { return nil }))
	m := jobs.NewManager(r, q, d)
	r.Start(context.Background(), 2)
	defer r.Stop()
	if s := m.Status(); !s.Started || s.Workers != 2 {
		t.Fatalf("incorrect running state: %+v", s)
	}
	r.Stop()
	if s := m.Status(); s.Started || s.Workers != 0 {
		t.Fatalf("incorrect stopped state: %+v", s)
	}
}
