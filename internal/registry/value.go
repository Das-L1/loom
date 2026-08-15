package registry

import (
	"fmt"
	"strconv"
	"strings"
)

// Value is a loosely-typed runtime value flowing along data wires.
//
// The reference editor (Discord Bot Builder) leans on JavaScript's coercion so
// that a "Text" port happily accepts a number. Go has no such luxury, so the
// coercion is made explicit here: every accessor answers "what would this look
// like as a T?" rather than failing. Node authors get the same ergonomics
// without the surprises of an untyped `any` everywhere.
type Value struct{ v any }

// V wraps a raw Go value.
func V(x any) Value { return Value{v: x} }

// Raw returns the underlying value, for nodes that need the real type.
func (v Value) Raw() any { return v.v }

// IsNil reports whether the value is absent.
func (v Value) IsNil() bool { return v.v == nil }

// String coerces to text. A nil value is the empty string, never "<nil>".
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

// Int coerces to a whole number. Unparseable values are 0.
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

// Float coerces to a floating point number. Unparseable values are 0.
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

// Bool coerces to a truth value using the usual "empty is false" rule.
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

// List coerces to a slice. A non-list value becomes a single-element list so
// that "for each" nodes work on scalars without the user inserting a wrapper.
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

// Map coerces to a keyed object, or nil if the value is not object-shaped.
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
