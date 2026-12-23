//go:build ignore

package service

import "context"

func Serve(ctx context.Context) {
	_ = context.Background()
	ctx2, cancel := context.WithCancel(ctx)
	_ = ctx2
	_ = cancel
}
