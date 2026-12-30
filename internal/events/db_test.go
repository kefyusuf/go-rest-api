package events_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/kefyusuf/go-rest-api/internal/events"
	"github.com/kefyusuf/go-rest-api/internal/testsupport"
)

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", testsupport.PostgresURL(t))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(5 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		t.Fatalf("test PostgreSQL unavailable: %v", err)
	}
	return db
}

func TestDBOutboxEnqueueDequeueMarkPublished(t *testing.T) {
	db := openDB(t)
	defer db.Close()

	box := events.NewDBOutbox(db)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if err := box.EnsureSchema(ctx); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}

	// Wipe the table between tests so each test sees only its
	// own rows. The events_outbox table is global; without this
	// a row from a previous test would be the first one Dequeue
	// returns and the assertion that the id matches the one we
	// just enqueued would fail.
	if _, err := db.ExecContext(ctx, `DELETE FROM events_outbox`); err != nil {
		t.Fatalf("clear outbox: %v", err)
	}
	defer db.Exec(`DELETE FROM events_outbox`)

	id := "test-" + time.Now().Format("150405.000000000")

	event := events.Event{
		ID:         id,
		Type:       "user.created",
		Topic:      "users",
		Key:        "1",
		Payload:    []byte(`{"id":1}`),
		OccurredAt: time.Now(),
	}

	if err := box.Enqueue(ctx, event); err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	got, ok, err := box.Dequeue(ctx)
	if err != nil {
		t.Fatalf("dequeue: %v", err)
	}
	if !ok {
		t.Fatal("expected a queued event")
	}
	if got.ID != id {
		t.Fatalf("expected id %q, got %q", id, got.ID)
	}
	if got.Type != "user.created" {
		t.Fatalf("expected type user.created, got %q", got.Type)
	}
	if string(got.Payload) != `{"id":1}` {
		t.Fatalf("payload mismatch: %q", string(got.Payload))
	}

	if err := box.MarkPublished(ctx, got); err != nil {
		t.Fatalf("mark published: %v", err)
	}

	// After mark-published the row is gone, so a fresh dequeue
	// must be empty.
	got, ok, err = box.Dequeue(ctx)
	if err != nil {
		t.Fatalf("second dequeue: %v", err)
	}
	if ok {
		t.Fatalf("expected queue empty after mark-published, got %+v", got)
	}
}

func TestDBOutboxLenCountsUnpublished(t *testing.T) {
	db := openDB(t)
	defer db.Close()

	box := events.NewDBOutbox(db)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := box.EnsureSchema(ctx); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}

	prefix := "test-len-" + time.Now().Format("150405.000000000")
	defer func() {
		_, _ = db.Exec(`DELETE FROM events_outbox WHERE id LIKE $1`, prefix+"%")
	}()

	if err := box.Enqueue(ctx, events.Event{ID: prefix + "-1", Type: "t", OccurredAt: time.Now()}); err != nil {
		t.Fatalf("enqueue 1: %v", err)
	}
	if err := box.Enqueue(ctx, events.Event{ID: prefix + "-2", Type: "t", OccurredAt: time.Now()}); err != nil {
		t.Fatalf("enqueue 2: %v", err)
	}

	if l := box.Len(); l != 2 {
		t.Fatalf("expected len 2, got %d", l)
	}
}
