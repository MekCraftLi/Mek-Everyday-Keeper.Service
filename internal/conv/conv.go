package conv

import (
	"math"
	"strconv"
	"strings"
)

// AsString converts JSON-decoded scalars to their string representation.
func AsString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return ""
		}
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}

// AsIntOK converts numeric or numeric-string values to int, reporting success.
func AsIntOK(v any) (int, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return int(x), true
	case int:
		return x, true
	case int64:
		return int(x), true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		if err != nil {
			return 0, false
		}
		return n, true
	default:
		return 0, false
	}
}

// AsInt converts v to int, returning 0 on failure.
func AsInt(v any) int {
	n, _ := AsIntOK(v)
	return n
}

// AsFloatOK converts numeric or numeric-string values to finite float64, reporting success.
func AsFloatOK(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return 0, false
		}
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

// AsFloat converts v to finite float64, returning 0 on failure.
func AsFloat(v any) float64 {
	f, _ := AsFloatOK(v)
	return f
}

// AsBool converts booleans, numbers, and common truthy strings to bool.
func AsBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0 && !math.IsNaN(x)
	case int:
		return x != 0
	case int64:
		return x != 0
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s == "true" || s == "1" || s == "yes"
	default:
		return false
	}
}

// AsStringSlice converts a JSON-decoded []any into trimmed non-empty strings.
func AsStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		if s := strings.TrimSpace(AsString(it)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// UniqueNonEmpty trims, drops empties, and deduplicates strings preserving first-seen order.
func UniqueNonEmpty(groups ...[]string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, g := range groups {
		for _, item := range g {
			s := strings.TrimSpace(item)
			if s == "" {
				continue
			}
			if _, ok := seen[s]; ok {
				continue
			}
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}

// RoundTo rounds v to the specified number of decimal places.
func RoundTo(v float64, decimals int) float64 {
	pow := math.Pow10(decimals)
	return math.Round(v*pow) / pow
}

// Ptr returns a pointer to a copy of v.
func Ptr[T any](v T) *T {
	c := v
	return &c
}

// CopyPtr returns a shallow copy of the value pointed to by p, or nil if p is nil.
func CopyPtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	c := *p
	return &c
}
