package events

import (
	"sync"
	"time"
)

type Event struct {
	Type    string `json:"type"` // window | idle | session | journal | asset | annotation
	TS      int64  `json:"ts"`
	Payload any    `json:"payload"`
}

// Bus is a lightweight non-blocking pub/sub hub for live NDJSON watch streams.
type Bus struct {
	mu   sync.RWMutex
	subs map[uint64]chan Event
	seq  uint64
}

func NewBus() *Bus {
	return &Bus{
		subs: make(map[uint64]chan Event),
	}
}

func (b *Bus) Subscribe(buffer int) (uint64, <-chan Event) {
	if buffer <= 0 {
		buffer = 32
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	id := b.seq
	ch := make(chan Event, buffer)
	b.subs[id] = ch
	return id, ch
}

func (b *Bus) Unsubscribe(id uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if ch, ok := b.subs[id]; ok {
		delete(b.subs, id)
		close(ch)
	}
}

func (b *Bus) Publish(eventType string, payload any) {
	if b == nil {
		return
	}
	ev := Event{
		Type:    eventType,
		TS:      time.Now().UTC().UnixMilli(),
		Payload: payload,
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, ch := range b.subs {
		select {
		case ch <- ev:
		default:
			// Drop if subscriber is slow so core ingestion is never blocked.
		}
	}
}
