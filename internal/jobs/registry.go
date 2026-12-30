package jobs

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

type Registry struct {
	mu        sync.RWMutex
	handlers  map[string]Handler
	queue     Queue
	dead      DeadLetter
	logger    *slog.Logger
	started   bool
	stopped   bool
	workers   int
	cancel    context.CancelFunc
	startOnce sync.Once
	stopOnce  sync.Once
	wg        sync.WaitGroup
}

func NewRegistry(queue Queue, dead DeadLetter, logger *slog.Logger) *Registry {
	if logger == nil {
		logger = slog.Default()
	}
	return &Registry{
		handlers: make(map[string]Handler),
		queue:    queue,
		dead:     dead,
		logger:   logger,
	}
}

func (r *Registry) Register(jobType string, h Handler) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.handlers[jobType] = h
}

func (r *Registry) Enqueue(ctx context.Context, jobType string, payload []byte) error {
	job := Job{
		ID:         newID(),
		Type:       jobType,
		Payload:    payload,
		MaxRetries: 2,
		EnqueuedAt: time.Now(),
		RunAfter:   time.Now(),
	}
	return r.queue.Enqueue(ctx, job)
}

func (r *Registry) Start(ctx context.Context, workers int) {
	if workers <= 0 {
		workers = 1
	}
	r.startOnce.Do(func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.stopped {
			return
		}
		workerCtx, cancel := context.WithCancel(ctx)
		r.cancel = cancel
		r.started = true
		r.workers = workers
		for i := 0; i < workers; i++ {
			r.wg.Add(1)
			go r.workerLoop(workerCtx, i)
		}
	})
}

func (r *Registry) Stop() {
	r.stopOnce.Do(func() {
		r.mu.Lock()
		r.stopped = true
		if r.cancel != nil {
			r.cancel()
		}
		r.mu.Unlock()
		_ = r.queue.Close()
		r.wg.Wait()
	})
}

func (r *Registry) workerLoop(ctx context.Context, id int) {
	defer r.wg.Done()
	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.workers--
		r.started = r.workers > 0
	}()
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		job, ok, err := r.queue.Dequeue(ctx)
		if err != nil {
			if errors.Is(err, ErrQueueClosed) || ctx.Err() != nil {
				return
			}
			r.logger.Error("queue dequeue failed",
				slog.Int("worker", id),
				slog.String("error", err.Error()))
			if !waitForWork(ctx) {
				return
			}
			continue
		}
		if !ok {
			if !waitForWork(ctx) {
				return
			}
			continue
		}

		r.runJob(ctx, id, job)
	}
}

func waitForWork(ctx context.Context) bool {
	timer := time.NewTimer(100 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (r *Registry) runJob(ctx context.Context, workerID int, job Job) {
	r.mu.RLock()
	h, ok := r.handlers[job.Type]
	r.mu.RUnlock()

	job.Attempts++
	var err error
	if !ok {
		err = errNoHandler{jobType: job.Type}
	} else {
		jobCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err = h.Handle(jobCtx, job)
		cancel()
	}
	// Use the worker context rather than the possibly expired handler
	// deadline for settlement; cancellation can leave Redis receipts pending.
	if err == nil {
		if ackErr := r.queue.Ack(ctx, job); ackErr != nil {
			r.logger.Error("queue ack failed", "job_id", job.ID, "error", ackErr)
		}
		return
	}
	job.LastError = err.Error()
	r.logger.Warn("job failed", "worker", workerID, "job_id", job.ID, "attempts", job.Attempts, "error", err)
	if job.Attempts > job.MaxRetries {
		if r.dead != nil {
			if deadErr := r.dead.Add(job, err.Error()); deadErr != nil {
				r.logger.Error("dead-letter write failed; receipt not acknowledged", "job_id", job.ID, "error", deadErr)
				return
			}
		}
		if ackErr := r.queue.Ack(ctx, job); ackErr != nil {
			r.logger.Error("terminal ack failed", "job_id", job.ID, "error", ackErr)
		}
		return
	}
	if nackErr := r.queue.Nack(ctx, job, err); nackErr != nil {
		r.logger.Error("queue nack failed", "job_id", job.ID, "error", nackErr)
	}
}

type errNoHandler struct{ jobType string }

func (e errNoHandler) Error() string { return "no handler for job type " + e.jobType }
