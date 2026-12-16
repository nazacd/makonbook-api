package marker

import (
	"container/list"
	"sync"
)

// cache keeps the latest results, at most size of them (least recently used
// out first). Marks never change for the same item, check and answer, so
// nothing expires.
type cache struct {
	mu    sync.Mutex
	size  int
	order *list.List // front: most recent
	byKey map[string]*list.Element
}

type entry struct {
	key  string
	mark Mark
}

func newCache(size int) *cache {
	if size <= 0 {
		return nil
	}
	return &cache{size: size, order: list.New(), byKey: map[string]*list.Element{}}
}

func (c *cache) get(key string) (Mark, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.byKey[key]
	if !ok {
		return Mark{}, false
	}
	c.order.MoveToFront(e)
	m := e.Value.(*entry).mark //nolint:forcetypeassert // only entries go in
	return Mark{Result: m.Result, Parts: append([]Part(nil), m.Parts...)}, true
}

func (c *cache) put(key string, m Mark) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m.Parts = append([]Part(nil), m.Parts...)
	m.Fast = false
	if e, ok := c.byKey[key]; ok {
		e.Value.(*entry).mark = m //nolint:forcetypeassert // only entries go in
		c.order.MoveToFront(e)
		return
	}
	c.byKey[key] = c.order.PushFront(&entry{key: key, mark: m})
	for c.order.Len() > c.size {
		last := c.order.Back()
		c.order.Remove(last)
		delete(c.byKey, last.Value.(*entry).key) //nolint:forcetypeassert // only entries go in
	}
}

// cached is how many results are kept (for tests).
func (c *Client) cached() int {
	if c == nil || c.cache == nil {
		return 0
	}
	c.cache.mu.Lock()
	defer c.cache.mu.Unlock()
	return c.cache.order.Len()
}
