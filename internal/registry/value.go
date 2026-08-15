package registry

import (
	"fmt"
	"strconv"
	"strings"
)

type Value struct{ v any }

func V(x any) Value { return Value{v: x} }

func (v Value) Raw() any { return v.v }

func (v Value) IsNil() bool { return v.v == nil }

func (v Value) String() string {
	switch x := v.v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	default:
		return fmt.Sprint(x)
	}
}

func (v Value) Int() int64 {
	switch x := v.v.(type) {
	case int:
		return int64(x)
	case int64:
		return x
	case float64:
		return int64(x)
	case bool:
		if x {
			return 1
		}
		return 0
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		if err == nil {
			return n
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err == nil {
			return int64(f)
		}
	}
	return 0
}

func (v Value) Float() float64 {
	switch x := v.v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case bool:
		if x {
			return 1
		}
		return 0
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err == nil {
			return f
		}
	}
	return 0
}

func (v Value) Bool() bool {
	switch x := v.v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		s := strings.ToLower(strings.TrimSpace(x))
		return s != "" && s != "false" && s != "0" && s != "no"
	case float64:
		return x != 0
	case int:
		return x != 0
	case int64:
		return x != 0
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	}
	return true
}

func (v Value) List() []Value {
	switch x := v.v.(type) {
	case nil:
		return nil
	case []Value:
		return x
	case []any:
		out := make([]Value, len(x))
		for i, e := range x {
			out[i] = V(e)
		}
		return out
	case []string:
		out := make([]Value, len(x))
		for i, e := range x {
			out[i] = V(e)
		}
		return out
	}
	return []Value{v}
}

func (v Value) Map() map[string]Value {
	switch x := v.v.(type) {
	case map[string]Value:
		return x
	case map[string]any:
		out := make(map[string]Value, len(x))
		for k, e := range x {
			out[k] = V(e)
		}
		return out
	}
	return nil
}
