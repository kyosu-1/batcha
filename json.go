package batcha

import (
	"encoding/json"
	"reflect"
	"unicode"
)

// toMap converts an AWS SDK struct into a JSON-ready map.
//
// Struct field names are passed through keyFn (nil keeps the SDK's PascalCase
// names). Keys of map-typed fields (tags, parameters, log options, EKS labels,
// resource limits, ...) are user-defined and are always kept as-is; the
// decision is made from the Go type, not from the key name.
//
// Unset values (nil pointers, empty slices/maps/structs, empty enums) are
// omitted so that a sparse local template and a fully populated API response
// compare equal.
func toMap(v any, keyFn func(string) string) map[string]any {
	out, _ := convertValue(reflect.ValueOf(v), keyFn)
	m, _ := out.(map[string]any)
	if m == nil {
		m = map[string]any{}
	}
	return m
}

// convertValue returns the converted value and whether it should be kept.
func convertValue(rv reflect.Value, keyFn func(string) string) (any, bool) {
	switch rv.Kind() {
	case reflect.Invalid:
		return nil, false
	case reflect.Pointer, reflect.Interface:
		if rv.IsNil() {
			return nil, false
		}
		elem := rv.Elem()
		switch elem.Kind() {
		case reflect.Struct, reflect.Map, reflect.Slice, reflect.Pointer, reflect.Interface:
			return convertValue(elem, keyFn)
		}
		// An explicitly set scalar (e.g. an empty string value) is kept.
		return elem.Interface(), true
	case reflect.Struct:
		t := rv.Type()
		m := make(map[string]any, rv.NumField())
		for i := 0; i < rv.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			child, ok := convertValue(rv.Field(i), keyFn)
			if !ok {
				continue
			}
			key := f.Name
			if keyFn != nil {
				key = keyFn(key)
			}
			m[key] = child
		}
		return m, len(m) > 0
	case reflect.Map:
		m := make(map[string]any, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			child, ok := convertValue(iter.Value(), keyFn)
			if !ok {
				child = nil
			}
			m[iter.Key().String()] = child
		}
		return m, len(m) > 0
	case reflect.Slice, reflect.Array:
		s := make([]any, rv.Len())
		for i := range s {
			child, ok := convertValue(rv.Index(i), keyFn)
			if !ok {
				// Keep positions stable; an empty element stays an element.
				child = emptyElement(rv.Index(i))
			}
			s[i] = child
		}
		return s, len(s) > 0
	case reflect.String:
		// Enum types (named strings) use "" for "not set".
		if rv.Type().PkgPath() != "" && rv.Len() == 0 {
			return nil, false
		}
		return rv.String(), true
	default:
		return rv.Interface(), true
	}
}

func emptyElement(rv reflect.Value) any {
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return nil
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Struct, reflect.Map:
		return map[string]any{}
	case reflect.Slice, reflect.Array:
		return []any{}
	case reflect.String:
		return ""
	}
	return nil
}

// formatJSON renders an SDK struct as indented JSON using toMap.
func formatJSON(v any, keyFn func(string) string) ([]byte, error) {
	return json.MarshalIndent(toMap(v, keyFn), "", "  ")
}

// toCamelCase converts a PascalCase string to camelCase.
func toCamelCase(s string) string {
	if s == "" {
		return s
	}
	runes := []rune(s)
	runes[0] = unicode.ToLower(runes[0])
	return string(runes)
}
