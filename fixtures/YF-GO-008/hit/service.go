//go:build ignore

package service

import "unsafe"

func Ptr(p *int) uintptr {
	return uintptr(unsafe.Pointer(p))
}
