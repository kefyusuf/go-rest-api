package jobs_test

import (
	"context"
	"github.com/kefyusuf/go-rest-api/internal/testsupport"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/kefyusuf/go-rest-api/internal/jobs"
)

func jobsRedisClient(t *testing.T) *redis.Client {
	return testsupport.Redis(t, 5)
}

func TestRedisQueueEnqueueDequeue(t *testing.T) {
	client := jobsRedisClient(t)
	defer client.Close()

	stream := "test-queue-" + time.Now().Format("150405.000000000")
	defer client.Del(context.Background(), stream, stream+":delayed")

	q, err := jobs.NewRedisQueue(client, jobs.RedisConfig{
		Stream:   stream,
		Group:    "test-group",
		Consumer: "test-consumer",
	})
	if err != nil {
		t.Fatalf("construct: %v", err)
	}

	ctx := context.Background()
	job := jobs.Job{
		ID:         "j1",
		Type:       "welcome_email",
		Payload:    []byte(`{"email":"ada@example.com"}`),
		MaxRetries: 3,
		EnqueuedAt: time.Now(),
		RunAfter:   time.Now(),
	}
	if err := q.Enqueue(ctx, job); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	got, ok, err := q.Dequeue(ctx)
	if err != nil {
		t.Fatalf("dequeue: %v", err)
	}
	if !ok {
		t.Fatal("expected a job")
	}
	if got.ID != job.ID {
		t.Fatalf("application ID changed: %s", got.ID)
	}
	if got.Type != "welcome_email" {
		t.Fatalf("expected type welcome_email, got %q", got.Type)
	}
	if string(got.Payload) != `{"email":"ada@example.com"}` {
		t.Fatalf("payload mismatch: %q", string(got.Payload))
	}

	if err := q.Ack(ctx, got); err != nil {
		t.Fatalf("ack: %v", err)
	}
	if q.Len() != 0 {
		t.Fatalf("acknowledged stream history counted as pending: %d", q.Len())
	}
}

func TestRedisQueueNackReschedules(t *testing.T) {
	client := jobsRedisClient(t)
	defer client.Close()

	stream := "test-nack-" + time.Now().Format("150405.000000000")
	defer client.Del(context.Background(), stream, stream+":delayed")

	q, err := jobs.NewRedisQueue(client, jobs.RedisConfig{
		Stream:   stream,
		Group:    "test-group",
		Consumer: "test-consumer",
	})
	if err != nil {
		t.Fatalf("construct: %v", err)
	}

	ctx := context.Background()
	job := jobs.Job{
		ID:         "j2",
		Type:       "send_sms",
		Payload:    []byte(`{"to":"+90"}`),
		MaxRetries: 3,
		EnqueuedAt: time.Now(),
		RunAfter:   time.Now(),
	}
	if err := q.Enqueue(ctx, job); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	got, ok, err := q.Dequeue(ctx)
	if err != nil || !ok {
		t.Fatalf("dequeue: ok=%v err=%v", ok, err)
	}

	got.Attempts = 1 // registry increments once per execution
	start := time.Now()
	if err := q.Nack(ctx, got, errTest); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		retry, ok, err := q.Dequeue(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		if time.Since(start) < time.Second {
			t.Fatal("retry delivered before backoff")
		}
		if retry.ID != job.ID || retry.Attempts != 1 {
			t.Fatalf("retry identity/attempts: %+v", retry)
		}
		if err := q.Ack(ctx, retry); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatal("retry not delivered")

}

func TestRedisQueueLen(t *testing.T) {
	client := jobsRedisClient(t)
	defer client.Close()

	stream := "test-len-" + time.Now().Format("150405.000000000")
	defer client.Del(context.Background(), stream, stream+":delayed")

	q, err := jobs.NewRedisQueue(client, jobs.RedisConfig{
		Stream:   stream,
		Group:    "test-group",
		Consumer: "test-consumer",
	})
	if err != nil {
		t.Fatalf("construct: %v", err)
	}

	if l := q.Len(); l != 0 {
		t.Fatalf("expected empty queue, got len %d", l)
	}

	for i := 0; i < 3; i++ {
		if err := q.Enqueue(context.Background(), jobs.Job{
			ID:         "j" + string(rune('a'+i)),
			Type:       "t",
			EnqueuedAt: time.Now(),
			RunAfter:   time.Now(),
		}); err != nil {
			t.Fatalf("enqueue %d: %v", i, err)
		}
	}

	if l := q.Len(); l != 3 {
		t.Fatalf("expected len 3, got %d", l)
	}
}

var errTest = redisErrTest{}

type redisErrTest struct{}

func (redisErrTest) Error() string { return "transient test error" }
