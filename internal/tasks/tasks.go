// Package tasks runs long AI jobs in the background so pages stay responsive.
package tasks

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Task is a background job.
type Task struct {
	ID        string    `json:"id"`
	Profile   string    `json:"profile"`
	Title     string    `json:"title"`
	Status    string    `json:"status"` // running | done | error
	Log       []string  `json:"log"`
	Error     string    `json:"error"`
	Redirect  string    `json:"redirect"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at"`
	cancel    context.CancelFunc
}

// Manager keeps tasks in memory.
type Manager struct {
	mu    sync.Mutex
	tasks map[string]*Task
	n     int
}

// New makes a manager.
func New() *Manager { return &Manager{tasks: map[string]*Task{}} }

// Reporter lets a task log progress.
type Reporter struct {
	m  *Manager
	id string
}

// Logf appends a progress line.
func (r Reporter) Logf(format string, a ...any) {
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	if t, ok := r.m.tasks[r.id]; ok {
		t.Log = append(t.Log, fmt.Sprintf(format, a...))
		if len(t.Log) > 300 {
			t.Log = t.Log[len(t.Log)-300:]
		}
	}
}

// SetRedirect sets where the UI goes when done.
func (r Reporter) SetRedirect(u string) {
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	if t, ok := r.m.tasks[r.id]; ok {
		t.Redirect = u
	}
}

// Start launches fn in the background and returns the task id.
func (m *Manager) Start(profile, title, redirect string, fn func(ctx context.Context, r Reporter) error) string {
	m.mu.Lock()
	m.n++
	id := fmt.Sprintf("t%d", m.n)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	t := &Task{ID: id, Profile: profile, Title: title, Status: "running", Redirect: redirect, StartedAt: time.Now(), cancel: cancel}
	m.tasks[id] = t
	m.mu.Unlock()
	go func() {
		defer cancel()
		var err error
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					err = fmt.Errorf("erro interno: %v", rec)
				}
			}()
			err = fn(ctx, Reporter{m, id})
		}()
		m.mu.Lock()
		defer m.mu.Unlock()
		t.EndedAt = time.Now()
		if err != nil {
			t.Status, t.Error = "error", err.Error()
		} else {
			t.Status = "done"
		}
	}()
	return id
}

// Get returns a copy of a task.
func (m *Manager) Get(id string) (Task, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok {
		return Task{}, false
	}
	c := *t
	c.Log = append([]string(nil), t.Log...)
	return c, true
}

// Cancel stops a task.
func (m *Manager) Cancel(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t, ok := m.tasks[id]; ok && t.cancel != nil {
		t.cancel()
	}
}

// Recent lists the latest tasks of a profile.
func (m *Manager) Recent(profile string, n int) []Task {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Task
	for _, t := range m.tasks {
		if t.Profile == profile {
			c := *t
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// Running reports whether a profile has a running task with this title.
func (m *Manager) Running(profile, title string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.tasks {
		if t.Profile == profile && t.Title == title && t.Status == "running" {
			return t.ID, true
		}
	}
	return "", false
}
