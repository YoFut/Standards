//go:build ignore

package service

import "errors"

func Save() {
	_ = doWrite()
}

func doWrite() error { return errors.New("x") }
