package events_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kefyusuf/go-rest-api/internal/events"
)

type observedOutbox struct {
	events.Outbox
	idle        chan struct{}
	failDequeue atomic.Bool
	failAck     atomic.Bool
}

func (o *observedOutbox) Dequeue(ctx context.Context) (events.Event, bool, error) {
	if o.failDequeue.CompareAndSwap(true, false) {
		return events.Event{}, false, errors.New("temporary DB failure")
	}
	e, ok, err := o.Outbox.Dequeue(ctx)
	if !ok && err == nil && o.idle != nil {
		select {
		case o.idle <- struct{}{}:
		default:
		}
	}
	return e, ok, err
}
func (o *observedOutbox) MarkPublished(ctx context.Context, e events.Event) error {
	if o.failAck.CompareAndSwap(true, false) {
		return errors.New("temporary acknowledgement failure")
	}
	return o.Outbox.MarkPublished(ctx, e)
}

type publisherFunc func(context.Context, events.Event) error

func (p publisherFunc) Publish(ctx context.Context, e events.Event) error { return p(ctx, e) }
func (p publisherFunc) Close() error                                      { return nil }

func withDBOutbox(t *testing.T) *events.DBOutbox {
	t.Helper()
	db := openDB(t)
	t.Cleanup(func() { db.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	box := events.NewDBOutbox(db)
	if err := box.EnsureSchema(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM events_outbox"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec("DELETE FROM events_outbox"); err != nil {
			t.Error(err)
		}
	})
	return box
}

func startDispatcher(t *testing.T, o events.Outbox, p events.Publisher) (context.Context, <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { events.NewDispatcher(o, p, newTestLogger()).Run(ctx); close(done) }()
	t.Cleanup(func() {
		cancel()
		_ = o.Close()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("dispatcher did not stop")
		}
	})
	return ctx, done
}

func TestDispatcherPostgresIdleThenEnqueue(t *testing.T) {
	box := &observedOutbox{Outbox: withDBOutbox(t), idle: make(chan struct{}, 1)}
	published := make(chan string, 1)
	ctx, done := startDispatcher(t, box, publisherFunc(func(_ context.Context, e events.Event) error { published <- e.ID; return nil }))
	select {
	case <-box.idle:
	case <-time.After(2 * time.Second):
		t.Fatal("no idle observation")
	}
	if err := box.Enqueue(ctx, events.Event{ID: "late", Type: "test"}); err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-published:
		if id != "late" {
			t.Fatalf("id %s", id)
		}
	case <-done:
		t.Fatal("dispatcher exited on empty outbox")
	case <-time.After(3 * time.Second):
		t.Fatal("late event not published")
	}
}

func TestDispatcherPostgresRetriesDequeuePublishAndAck(t *testing.T) {
	box := &observedOutbox{Outbox: withDBOutbox(t)}
	box.failDequeue.Store(true)
	box.failAck.Store(true)
	if err := box.Enqueue(context.Background(), events.Event{ID: "stable-event", Type: "test"}); err != nil {
		t.Fatal(err)
	}
	published := make(chan string, 4)
	var calls atomic.Int32
	_, done := startDispatcher(t, box, publisherFunc(func(_ context.Context, e events.Event) error {
		published <- e.ID
		if calls.Add(1) == 1 {
			return errors.New("broker unavailable")
		}
		return nil
	}))
	for i := 0; i < 3; i++ {
		select {
		case id := <-published:
			if id != "stable-event" {
				t.Fatalf("id changed: %s", id)
			}
		case <-done:
			t.Fatal("dispatcher exited after transient failure")
		case <-time.After(3 * time.Second):
			t.Fatal("event not retried")
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for box.Len() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if box.Len() != 0 {
		t.Fatal("unacknowledged row remains")
	}
}

func TestPostgresCompetingDispatchersMayOverlap(t *testing.T) {
	box := withDBOutbox(t)
	if err := box.Enqueue(context.Background(), events.Event{ID: "shared-event", Type: "test"}); err != nil {
		t.Fatal(err)
	}
	ids := make(chan string, 2)
	release := make(chan struct{})
	p := publisherFunc(func(ctx context.Context, e events.Event) error {
		select {
		case ids <- e.ID:
		case <-ctx.Done():
			return ctx.Err()
		}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	startDispatcher(t, box, p)
	select {
	case id := <-ids:
		if id != "shared-event" {
			t.Fatal(id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("first dispatcher not running")
	}
	startDispatcher(t, box, p)
	select {
	case id := <-ids:
		if id != "shared-event" {
			t.Fatal(id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("second dispatcher did not observe unacked event")
	}
	close(release)
}

func TestMemoryDispatcherCancellationWhileIdle(t *testing.T) {
	o := events.NewOutbox()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		events.NewDispatcher(o, events.NewLoggingPublisher(newTestLogger()), newTestLogger()).Run(ctx)
		close(done)
	}()
	defer o.Close()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("idle dispatcher ignored cancellation")
	}
}
