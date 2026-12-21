//go:build ignore

package service

import "sync"

type Holder struct {
	mu sync.Mutex
}

func Copy(h Holder) {
	h2 := h
	_ = h2
}

func Consume(h Holder) {
	_ = h
}
