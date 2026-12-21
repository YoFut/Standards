//go:build ignore

package service

type OrderEntity struct {
	Meta map[string]any
}

func Assert(v any) string {
	return v.(string)
}
