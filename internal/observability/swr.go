package observability

import (
	"sync"
	"time"
)

// swrCache is a small stale-while-revalidate cache for expensive rankings.
// A fresh entry is returned as is. A stale one is returned immediately while
// a single background computation replaces it, so an open dashboard never
// waits on a log scan after its first load. Only a missing entry, or one too
// old to be worth showing, makes the caller wait — and concurrent callers
// share that one computation.
type swrCache[T any] struct {
	mu      sync.Mutex
	entries map[string]*swrEntry[T]
	flight  sync.Mutex
}

type swrEntry[T any] struct {
	value      T
	computed   time.Time
	refreshing bool
}

// maxStaleFactor is how many TTLs old an entry may be and still be served
// while it is refreshed.
const maxStaleFactor = 4

func (c *swrCache[T]) get(key string, ttl time.Duration, compute func() (T, error)) (T, error) {
	c.mu.Lock()
	entry := c.entries[key]
	if entry != nil {
		age := time.Since(entry.computed)
		if age < ttl {
			value := entry.value
			c.mu.Unlock()
			return value, nil
		}
		if age < maxStaleFactor*ttl {
			value := entry.value
			if !entry.refreshing {
				entry.refreshing = true
				go func() {
					fresh, err := c.compute(compute)
					c.mu.Lock()
					if err == nil {
						if c.entries == nil {
							c.entries = make(map[string]*swrEntry[T])
						}
						c.entries[key] = &swrEntry[T]{value: fresh, computed: time.Now()}
					} else {
						entry.refreshing = false
					}
					c.mu.Unlock()
				}()
			}
			c.mu.Unlock()
			return value, nil
		}
	}
	c.mu.Unlock()

	c.flight.Lock()
	defer c.flight.Unlock()
	c.mu.Lock()
	if entry = c.entries[key]; entry != nil && time.Since(entry.computed) < ttl {
		value := entry.value
		c.mu.Unlock()
		return value, nil
	}
	c.mu.Unlock()
	value, err := compute()
	if err != nil {
		return value, err
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = make(map[string]*swrEntry[T])
	}
	c.entries[key] = &swrEntry[T]{value: value, computed: time.Now()}
	c.mu.Unlock()
	return value, nil
}

// compute runs one computation at a time across the whole cache.
func (c *swrCache[T]) compute(compute func() (T, error)) (T, error) {
	c.flight.Lock()
	defer c.flight.Unlock()
	return compute()
}

// reset drops every entry. A refresh already running may still store its
// result, which is at worst one TTL stale.
func (c *swrCache[T]) reset() {
	c.mu.Lock()
	c.entries = nil
	c.mu.Unlock()
}
