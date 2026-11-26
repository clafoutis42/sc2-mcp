package usecase

import (
	"container/list"
	"sync"
)

type lru struct {
	mu    sync.Mutex
	size  int
	order *list.List // front = most recent; values are *lruEntry
	items map[string]*list.Element
}

type lruEntry struct {
	id string
	a  *Analyzed
}

// NewLRU returns a goroutine-safe least-recently-used cache holding at most
// size games (minimum 1).
func NewLRU(size int) ReplayCache {
	if size < 1 {
		size = 1
	}
	return &lru{size: size, order: list.New(), items: map[string]*list.Element{}}
}

func (c *lru) Get(id string) (*Analyzed, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.items[id]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(e)
	return e.Value.(*lruEntry).a, true
}

func (c *lru) Put(id string, a *Analyzed) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.items[id]; ok {
		e.Value.(*lruEntry).a = a
		c.order.MoveToFront(e)
		return
	}
	c.items[id] = c.order.PushFront(&lruEntry{id: id, a: a})
	for c.order.Len() > c.size {
		old := c.order.Back()
		c.order.Remove(old)
		delete(c.items, old.Value.(*lruEntry).id)
	}
}
