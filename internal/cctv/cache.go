package cctv

import (
	"container/list"
	"net/http"
	"sync"
)

// segmentCache is a size-bounded in-memory LRU for TS/segment bytes.
type segmentCache struct {
	mu       sync.Mutex
	maxBytes int64
	curBytes int64
	items    map[string]*list.Element
	lru      *list.List
	hits     int64
	misses   int64
}

type segItem struct {
	key     string
	data    []byte
	headers http.Header
	size    int64
}

func newSegmentCache(maxMB int) *segmentCache {
	if maxMB < 0 {
		maxMB = 0
	}
	return &segmentCache{
		maxBytes: int64(maxMB) << 20,
		items:    map[string]*list.Element{},
		lru:      list.New(),
	}
}

func (c *segmentCache) get(key string) (*segItem, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.lru.MoveToFront(el)
		c.hits++
		return el.Value.(*segItem), true
	}
	c.misses++
	return nil, false
}

func (c *segmentCache) has(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.items[key]
	return ok
}

func (c *segmentCache) put(key string, data []byte, headers http.Header) {
	if c.maxBytes <= 0 || int64(len(data)) > c.maxBytes/2 {
		return
	}
	cp := make([]byte, len(data))
	copy(cp, data)
	item := &segItem{key: key, data: cp, headers: headers.Clone(), size: int64(len(cp))}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.lru.Remove(el)
		delete(c.items, key)
		c.curBytes -= el.Value.(*segItem).size
	}
	for c.curBytes+item.size > c.maxBytes && c.lru.Len() > 0 {
		back := c.lru.Back()
		c.lru.Remove(back)
		old := back.Value.(*segItem)
		delete(c.items, old.key)
		c.curBytes -= old.size
	}
	el := c.lru.PushFront(item)
	c.items[key] = el
	c.curBytes += item.size
}

// Stats returns count, size_mb, hit_rate, hits and misses for /health and /diag.
func (c *segmentCache) Stats() (count int, sizeMB float64, hitRate float64, hits, misses int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	total := c.hits + c.misses
	rate := 0.0
	if total > 0 {
		rate = float64(c.hits) * 100 / float64(total)
	}
	return c.lru.Len(), float64(c.curBytes) / 1024 / 1024, rate, c.hits, c.misses
}
