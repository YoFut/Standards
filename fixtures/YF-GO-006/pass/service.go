//go:build ignore

package service

import "sync"

type Holder struct {
	mu sync.Mutex
}

func Use(h *Holder) {
	h.mu.Lock()
	h.mu.Unlock()
}
