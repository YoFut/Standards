//go:build ignore

package service

import (
	"io"
	"time"
)

func Read(r io.Reader) {
	data, _ := io.ReadAll(r)
	_ = data
	for i := 0; i < 3; i++ {
		go func() {}()
	}
}

func Wait(done bool) {
	for !done {
		time.Sleep(time.Millisecond)
	}
}
