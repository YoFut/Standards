//go:build ignore

package service

import "context"

func Serve(ctx context.Context) {
	ctx2, cancel := context.WithCancel(ctx)
	defer cancel()
	_ = ctx2
}
