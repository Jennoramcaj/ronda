// Package projects caches the active DSN keys and their projects in memory.
// The cache is replaced as a whole on each refresh, so a revoked key stops
// working within one refresh interval (docs/architecture.md, "Chiavi DSN").
package projects

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"ronda/ingest/internal/store"
)

type Cache struct {
	mu        sync.RWMutex
	keys      map[string]store.Project
	byID      map[int64]store.Project
	retention time.Duration
}

type source interface {
	Keys(context.Context) (map[string]store.Project, error)
	EventsRetention(context.Context) (time.Duration, error)
}

// Load replaces the cache with the keys and the events retention from src.
func (c *Cache) Load(ctx context.Context, src source) error {
	keys, err := src.Keys(ctx)
	if err != nil {
		return err
	}
	retention, err := src.EventsRetention(ctx)
	if err != nil {
		return err
	}
	byID := make(map[int64]store.Project, len(keys))
	for _, p := range keys {
		byID[p.ID] = p
	}
	c.mu.Lock()
	c.keys, c.byID, c.retention = keys, byID, retention
	c.mu.Unlock()
	return nil
}

// Refresh reloads the cache every interval until ctx ends. A failed reload
// keeps the previous keys.
func (c *Cache) Refresh(ctx context.Context, src source, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := c.Load(ctx, src); err != nil && ctx.Err() == nil {
				slog.Warn("reloading DSN keys failed, keeping the previous ones", "error", err)
			}
		}
	}
}

// Key returns the project of an active key.
func (c *Cache) Key(key string) (store.Project, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	p, ok := c.keys[key]
	return p, ok
}

// Project returns a project that has at least one active key.
func (c *Cache) Project(id int64) (store.Project, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	p, ok := c.byID[id]
	return p, ok
}

// EventsRetention is the instance's events retention as last loaded.
func (c *Cache) EventsRetention() time.Duration {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.retention
}
