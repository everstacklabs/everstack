package runtime

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/everstacklabs/everstack/internal/lib/logger"
)

// TaskStatus represents the current state of an async task.
type TaskStatus string

const (
	TaskStatusPending   TaskStatus = "pending"
	TaskStatusRunning   TaskStatus = "running"
	TaskStatusCompleted TaskStatus = "completed"
	TaskStatusFailed    TaskStatus = "failed"
	TaskStatusCancelled TaskStatus = "cancelled"
)

// TaskRequest describes an async task to enqueue.
type TaskRequest struct {
	SessionID string
	AgentID   string
	TenantID  string
	Task      string // Human-readable task description
	RunFunc   func(ctx context.Context) (string, error)
}

// TaskResult is the outcome of a completed async task.
type TaskResult struct {
	TaskID    string
	Status    TaskStatus
	Result    string
	Error     string
	StartedAt time.Time
	Duration  time.Duration
}

// TaskHandle is returned to the caller after enqueuing a task.
type TaskHandle struct {
	TaskID   string
	ResultCh <-chan TaskResult // buffered(1), written once on completion
	Cancel   context.CancelFunc
}

// TaskQueue is the interface for async task execution.
type TaskQueue interface {
	Enqueue(ctx context.Context, req TaskRequest) (*TaskHandle, error)
	Status(ctx context.Context, taskID string) (TaskStatus, string, error)
	Cancel(ctx context.Context, taskID string) error
	Shutdown(ctx context.Context) error
	ResultCh() <-chan TaskResult
}

// taskEntry tracks a single in-flight task.
type taskEntry struct {
	id        string
	status    TaskStatus
	result    string
	err       string
	startedAt time.Time
	cancel    context.CancelFunc
}

// LocalTaskQueue executes tasks as goroutines with a concurrency limiter.
type LocalTaskQueue struct {
	mu        sync.RWMutex
	tasks     map[string]*taskEntry
	semaphore chan struct{}
	resultCh  chan TaskResult // fan-in channel read by the parent loop
	emitter   *Emitter
	wg        sync.WaitGroup
}

// NewLocalTaskQueue creates a new local task queue.
func NewLocalTaskQueue(maxConcurrent int, emitter *Emitter) *LocalTaskQueue {
	if maxConcurrent <= 0 {
		maxConcurrent = 5
	}
	return &LocalTaskQueue{
		tasks:     make(map[string]*taskEntry),
		semaphore: make(chan struct{}, maxConcurrent),
		resultCh:  make(chan TaskResult, 32),
		emitter:   emitter,
	}
}

// SetEmitter sets the emitter after construction (for deferred wiring).
func (q *LocalTaskQueue) SetEmitter(e *Emitter) { q.emitter = e }

// Enqueue adds a task to the queue and starts it when a slot is available.
func (q *LocalTaskQueue) Enqueue(ctx context.Context, req TaskRequest) (*TaskHandle, error) {
	taskID := uuid.New().String()
	taskCtx, cancel := context.WithCancel(ctx)

	entry := &taskEntry{
		id:     taskID,
		status: TaskStatusPending,
		cancel: cancel,
	}

	q.mu.Lock()
	q.tasks[taskID] = entry
	q.mu.Unlock()

	resultCh := make(chan TaskResult, 1)

	if q.emitter != nil {
		q.emitter.Emit(Event{
			Type:      EventTaskEnqueued,
			SessionID: req.SessionID,
			Timestamp: time.Now(),
			Data: map[string]interface{}{
				"task_id":  taskID,
				"agent_id": req.AgentID,
				"task":     truncateString(req.Task, 200),
			},
		})
	}

	q.wg.Add(1)
	go func() {
		defer q.wg.Done()

		// Acquire semaphore slot (blocks if at capacity)
		select {
		case q.semaphore <- struct{}{}:
		case <-taskCtx.Done():
			result := TaskResult{
				TaskID: taskID,
				Status: TaskStatusCancelled,
				Error:  "cancelled while waiting for slot",
			}
			q.mu.Lock()
			entry.status = TaskStatusCancelled
			entry.err = result.Error
			q.mu.Unlock()
			resultCh <- result
			q.resultCh <- result
			return
		}
		defer func() { <-q.semaphore }()

		// Mark as running
		startedAt := time.Now()
		q.mu.Lock()
		entry.status = TaskStatusRunning
		entry.startedAt = startedAt
		q.mu.Unlock()

		if q.emitter != nil {
			q.emitter.Emit(Event{
				Type:      EventTaskStarted,
				SessionID: req.SessionID,
				Timestamp: startedAt,
				Data: map[string]interface{}{
					"task_id": taskID,
				},
			})
		}

		// Execute
		resultStr, runErr := req.RunFunc(taskCtx)
		duration := time.Since(startedAt)

		var result TaskResult
		if runErr != nil {
			result = TaskResult{
				TaskID:    taskID,
				Status:    TaskStatusFailed,
				Error:     runErr.Error(),
				StartedAt: startedAt,
				Duration:  duration,
			}
			q.mu.Lock()
			entry.status = TaskStatusFailed
			entry.err = runErr.Error()
			q.mu.Unlock()

			if q.emitter != nil {
				q.emitter.Emit(Event{
					Type:      EventTaskFailed,
					SessionID: req.SessionID,
					Timestamp: time.Now(),
					Error:     runErr.Error(),
					Data: map[string]interface{}{
						"task_id":     taskID,
						"duration_ms": duration.Milliseconds(),
					},
				})
			}
		} else {
			result = TaskResult{
				TaskID:    taskID,
				Status:    TaskStatusCompleted,
				Result:    resultStr,
				StartedAt: startedAt,
				Duration:  duration,
			}
			q.mu.Lock()
			entry.status = TaskStatusCompleted
			entry.result = resultStr
			q.mu.Unlock()

			if q.emitter != nil {
				q.emitter.Emit(Event{
					Type:      EventTaskCompleted,
					SessionID: req.SessionID,
					Timestamp: time.Now(),
					Data: map[string]interface{}{
						"task_id":     taskID,
						"duration_ms": duration.Milliseconds(),
						"result":      truncateString(resultStr, 500),
					},
				})
			}
		}

		resultCh <- result
		q.resultCh <- result
	}()

	return &TaskHandle{
		TaskID:   taskID,
		ResultCh: resultCh,
		Cancel:   cancel,
	}, nil
}

// Status returns the current status and result of a task.
func (q *LocalTaskQueue) Status(_ context.Context, taskID string) (TaskStatus, string, error) {
	q.mu.RLock()
	defer q.mu.RUnlock()

	entry, ok := q.tasks[taskID]
	if !ok {
		return "", "", fmt.Errorf("task %s not found", taskID)
	}

	switch entry.status {
	case TaskStatusCompleted:
		return entry.status, entry.result, nil
	case TaskStatusFailed:
		return entry.status, entry.err, nil
	default:
		return entry.status, "", nil
	}
}

// Cancel cancels a running or pending task.
func (q *LocalTaskQueue) Cancel(_ context.Context, taskID string) error {
	q.mu.RLock()
	entry, ok := q.tasks[taskID]
	q.mu.RUnlock()

	if !ok {
		return fmt.Errorf("task %s not found", taskID)
	}

	entry.cancel()
	return nil
}

// ResultCh returns the fan-in channel for completed task results.
func (q *LocalTaskQueue) ResultCh() <-chan TaskResult {
	return q.resultCh
}

// Shutdown cancels all tasks and waits for completion.
func (q *LocalTaskQueue) Shutdown(ctx context.Context) error {
	q.mu.RLock()
	for _, entry := range q.tasks {
		entry.cancel()
	}
	q.mu.RUnlock()

	done := make(chan struct{})
	go func() {
		q.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		logger.Info("task_queue: all tasks completed during shutdown")
		return nil
	case <-ctx.Done():
		logger.Warn("task_queue: shutdown deadline exceeded")
		return ctx.Err()
	}
}

func truncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
