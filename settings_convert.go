package venom

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// builtinConverter returns the settings@BuiltinConversions converter for T,
// or false when T has no built-in conversion and needs a Parse function.
func builtinConverter[T any]() (func(any) (T, error), bool) {
	var zero T
	var f func(any) (any, error)
	switch any(zero).(type) {
	case string:
		f = convString
	case bool:
		f = convBool
	case int:
		f = func(raw any) (any, error) {
			n, err := convInt(raw, strconv.IntSize)
			return int(n), err
		}
	case int64:
		f = func(raw any) (any, error) { return convInt(raw, 64) }
	case float64:
		f = convFloat
	case time.Duration:
		f = convDuration
	case []string:
		f = convStrings
	default:
		return nil, false
	}
	return func(raw any) (T, error) {
		v, err := f(raw)
		if err != nil {
			return zero, err
		}
		return v.(T), nil
	}, true
}

func convError(raw any, want string) error {
	return fmt.Errorf("cannot convert %T %v to %s", raw, raw, want)
}

func convString(raw any) (any, error) {
	switch v := raw.(type) {
	case string:
		return v, nil
	case json.Number:
		return v.String(), nil
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return fmt.Sprint(v), nil
	}
	return nil, convError(raw, "string")
}

func convBool(raw any) (any, error) {
	switch v := raw.(type) {
	case bool:
		return v, nil
	case string:
		b, err := strconv.ParseBool(strings.TrimSpace(v))
		if err != nil {
			return nil, fmt.Errorf("invalid bool %q", v)
		}
		return b, nil
	}
	return nil, convError(raw, "bool")
}

// convInt converts raw to an integer that fits in bits.
func convInt(raw any, bits int) (int64, error) {
	lo, hi := int64(math.MinInt64), int64(math.MaxInt64)
	if bits == 32 {
		lo, hi = math.MinInt32, math.MaxInt32
	}
	check := func(n int64) (int64, error) {
		if n < lo || n > hi {
			return 0, fmt.Errorf("integer %d out of range", n)
		}
		return n, nil
	}
	switch v := raw.(type) {
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, bits)
		if err != nil {
			return 0, fmt.Errorf("invalid integer %q", v)
		}
		return n, nil
	case json.Number:
		n, err := strconv.ParseInt(v.String(), 10, bits)
		if err != nil {
			return 0, fmt.Errorf("invalid integer %q", v.String())
		}
		return n, nil
	}
	rv := reflect.ValueOf(raw)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return check(rv.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		u := rv.Uint()
		if u > math.MaxInt64 {
			return 0, fmt.Errorf("integer %d out of range", u)
		}
		return check(int64(u))
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		if f != math.Trunc(f) || math.IsInf(f, 0) || math.IsNaN(f) {
			return 0, fmt.Errorf("number %v is not an integer", f)
		}
		if f < -9.223372036854775808e18 || f >= 9.223372036854775808e18 {
			return 0, fmt.Errorf("number %v out of range", f)
		}
		return check(int64(f))
	}
	return 0, convError(raw, "integer")
}

func convFloat(raw any) (any, error) {
	switch v := raw.(type) {
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return nil, fmt.Errorf("invalid number %q", v)
		}
		return f, nil
	case json.Number:
		f, err := v.Float64()
		if err != nil {
			return nil, fmt.Errorf("invalid number %q", v.String())
		}
		return f, nil
	}
	rv := reflect.ValueOf(raw)
	switch rv.Kind() {
	case reflect.Float32, reflect.Float64:
		return rv.Float(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(rv.Int()), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return float64(rv.Uint()), nil
	}
	return nil, convError(raw, "float64")
}

func convDuration(raw any) (any, error) {
	switch v := raw.(type) {
	case time.Duration:
		return v, nil
	case string:
		d, err := time.ParseDuration(strings.TrimSpace(v))
		if err != nil {
			return nil, fmt.Errorf("invalid duration %q", v)
		}
		return d, nil
	}
	return nil, convError(raw, "time.Duration (a string with a unit, such as 30s)")
}

func convStrings(raw any) (any, error) {
	switch v := raw.(type) {
	case []string:
		return append([]string{}, v...), nil
	case []any:
		out := make([]string, 0, len(v))
		for _, e := range v {
			s, ok := e.(string)
			if !ok {
				return nil, fmt.Errorf("list element %T %v is not a string", e, e)
			}
			out = append(out, s)
		}
		return out, nil
	case string:
		out := []string{}
		for _, part := range strings.Split(v, ",") {
			if p := strings.TrimSpace(part); p != "" {
				out = append(out, p)
			}
		}
		return out, nil
	}
	return nil, convError(raw, "[]string")
}
