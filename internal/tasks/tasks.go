package tasks

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

type Status string

const (
	StatusRunning Status = "running"
	StatusOK      Status = "ok"
	StatusError   Status = "error"
)

type Task struct {
	ID         string    `json:"id"`
	Node       string    `json:"node"`
	Action     string    `json:"action"`
	Status     Status    `json:"status"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
	DurationMs int64     `json:"duration_ms"`
	Output     string    `json:"output"`
}

// Log maintains a Proxmox-style rolling history of live and completed system tasks.
type Log struct {
	mu      sync.RWMutex
	seq     atomic.Uint64
	maxKeep int
	items   []Task
}

func NewLog(maxKeep int) *Log {
	if maxKeep <= 0 {
		maxKeep = 100
	}
	return &Log{maxKeep: maxKeep, items: make([]Task, 0, maxKeep)}
}

func (l *Log) Start(node, action string) string {
	id := fmt.Sprintf("UPID:%s:%06d", node, l.seq.Add(1))
	t := Task{
		ID:        id,
		Node:      node,
		Action:    action,
		Status:    StatusRunning,
		StartedAt: time.Now().UTC(),
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.items = append([]Task{t}, l.items...)
	if len(l.items) > l.maxKeep {
		l.items = l.items[:l.maxKeep]
	}
	return id
}

func (l *Log) Update(id string, output string) {
	now := time.Now().UTC()
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.items {
		if l.items[i].ID == id {
			l.items[i].DurationMs = now.Sub(l.items[i].StartedAt).Milliseconds()
			l.items[i].Output = output
			return
		}
	}
}

func (l *Log) Finish(id string, status Status, output string) {
	now := time.Now().UTC()
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := range l.items {
		if l.items[i].ID == id {
			l.items[i].Status = status
			l.items[i].FinishedAt = now
			l.items[i].DurationMs = now.Sub(l.items[i].StartedAt).Milliseconds()
			l.items[i].Output = output
			return
		}
	}
}

func (l *Log) Record(node, action string, status Status, output string) {
	id := l.Start(node, action)
	l.Finish(id, status, output)
}

func (l *Log) List() []Task {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]Task, len(l.items))
	copy(out, l.items)
	return out
}
