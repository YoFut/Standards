//go:build ignore

package service

type OrderDTO struct {
	Meta map[string]any
}

func Assert(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}
