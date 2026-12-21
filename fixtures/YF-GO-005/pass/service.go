//go:build ignore

package service

import (
	"io"
	"time"
)

func Read(r io.Reader) {
	data, _ := io.ReadAll(io.LimitReader(r, 1024))
	_ = data
}

func Wait(ch <-chan struct{}) {
	select {
	case <-ch:
	case <-time.After(time.Second):
	}
}
