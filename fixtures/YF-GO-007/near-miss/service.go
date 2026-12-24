//go:build ignore

package service

type OrderDTO struct {
	Meta map[string]any
}

func AssertChecked(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

func AssertVarChecked(v any) (string, bool) {
	var s, ok = v.(string)
	return s, ok
}

func AssertSwitch(v any) string {
	switch x := v.(type) {
	case string:
		return x
	default:
		return ""
	}
}