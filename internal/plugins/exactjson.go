package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
)

// UnmarshalExact decodes data into v, which must be a pointer, like
// json.Unmarshal does, but only accepts a document that says exactly what the
// Go value can hold. It rejects:
//
//   - an object that has the same key twice, as RejectDuplicateKeys does;
//   - a key that the Go type has no field for;
//   - a key that names a field in another case, because the decoder of
//     encoding/json matches field names without regard to case, so that "Links"
//     would be read as "links";
//   - a field that has no omitempty or omitzero in its tag and is not in the
//     document, which includes the field of a key written in another case;
//   - data after the first JSON document.
//
// A value of a type that decodes itself, such as one with an UnmarshalJSON
// method, is not looked into, so that method has to be as strict as it needs
// to be. A null counts as present, so it is for the caller to refuse a value
// that the field cannot be null.
//
// Use it for a file whose keys decide something, such as what a person
// approved or which program runs.
func UnmarshalExact(data []byte, v any) error {
	if err := RejectDuplicateKeys(data); err != nil {
		return err
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(v); err != nil {
		return err
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("there is data after the JSON document")
	}

	return checkKeys(data, v, true)
}

// RejectKeyCaseVariants returns an error when data has a key that names a field
// of the Go type of v, which must be a pointer, only if case is ignored. That is
// what the decoder of encoding/json does, so that "Links" is read as "links".
//
// Unlike UnmarshalExact it accepts a key that the type has no field for, and a
// field that is missing, so it suits a decoder that is lenient on purpose. It
// does not decode anything, and it expects data to be valid JSON.
func RejectKeyCaseVariants(data []byte, v any) error {
	return checkKeys(data, v, false)
}

// checkKeys walks the document next to the type of v and compares the keys of
// every object with the names of the fields. When exact is set, a key that is
// not the name of a field is an error whatever the reason, and so is a missing
// field that is not optional.
func checkKeys(data []byte, v any, exact bool) error {
	t := reflect.TypeOf(v)
	if t == nil || t.Kind() != reflect.Pointer {
		return errors.New("the value to decode into must be a pointer")
	}

	var document any

	if err := json.Unmarshal(data, &document); err != nil {
		return err
	}

	return walkKeys(document, t.Elem(), "$", exact)
}

var (
	unmarshalerType = reflect.TypeFor[json.Unmarshaler]()
	textDecoderType = reflect.TypeFor[interface{ UnmarshalText([]byte) error }]()
)

// walkKeys checks the value of the document, which was decoded into the type t,
// and the values inside it. The path says where the value is.
func walkKeys(value any, t reflect.Type, path string, exact bool) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	// A type that decodes itself reads its keys as it sees fit.
	if pointer := reflect.PointerTo(t); pointer.Implements(unmarshalerType) || pointer.Implements(textDecoderType) {
		return nil
	}

	switch t.Kind() {
	case reflect.Struct:
		object, ok := value.(map[string]any)
		if !ok {
			return nil
		}

		return walkStruct(object, t, path, exact)
	case reflect.Map:
		object, ok := value.(map[string]any)
		if !ok {
			return nil
		}

		for _, key := range sortedKeys(object) {
			if err := walkKeys(object[key], t.Elem(), childPath(path, key), exact); err != nil {
				return err
			}
		}
	case reflect.Slice, reflect.Array:
		list, ok := value.([]any)
		if !ok {
			return nil
		}

		for i, item := range list {
			if err := walkKeys(item, t.Elem(), fmt.Sprintf("%s[%d]", path, i), exact); err != nil {
				return err
			}
		}
	default:
	}

	return nil
}

// keyField is a field of a struct as the decoder of encoding/json knows it.
type keyField struct {
	name     string
	typ      reflect.Type
	optional bool
}

// walkStruct compares the keys of an object with the fields of the struct.
func walkStruct(object map[string]any, t reflect.Type, path string, exact bool) error {
	fields := keyFields(t)

	for _, key := range sortedKeys(object) {
		index := slices.IndexFunc(fields, func(f keyField) bool { return f.name == key })
		if index < 0 {
			if i := slices.IndexFunc(fields, func(f keyField) bool { return strings.EqualFold(f.name, key) }); i >= 0 {
				return fmt.Errorf("%s: the key %q is written in another case, it must be %q", path, key, fields[i].name)
			}

			if exact {
				return fmt.Errorf("%s: the key %q is not one that is known here", path, key)
			}

			continue
		}

		if err := walkKeys(object[key], fields[index].typ, childPath(path, key), exact); err != nil {
			return err
		}
	}

	if !exact {
		return nil
	}

	for _, field := range fields {
		if _, found := object[field.name]; !found && !field.optional {
			return fmt.Errorf("%s: the key %q is missing, or is written in another case", path, field.name)
		}
	}

	return nil
}

// keyFields lists the fields of a struct that are read from a JSON object, the
// fields of an embedded struct included, in the order they are declared.
func keyFields(t reflect.Type) []keyField {
	var fields []keyField

	for i := range t.NumField() {
		field := t.Field(i)
		name, options, _ := strings.Cut(field.Tag.Get("json"), ",")

		if name == "-" && options == "" {
			continue
		}

		if field.Anonymous && name == "" {
			embedded := field.Type
			for embedded.Kind() == reflect.Pointer {
				embedded = embedded.Elem()
			}

			if embedded.Kind() == reflect.Struct {
				fields = append(fields, keyFields(embedded)...)

				continue
			}
		}

		if !field.IsExported() {
			continue
		}

		if name == "" {
			name = field.Name
		}

		fields = append(fields, keyField{
			name:     name,
			typ:      field.Type,
			optional: slices.Contains(strings.Split(options, ","), "omitempty") || slices.Contains(strings.Split(options, ","), "omitzero"),
		})
	}

	return fields
}

// sortedKeys returns the keys of the object in order, so that the first problem
// that is reported is always the same.
func sortedKeys(object map[string]any) []string {
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}

	slices.Sort(keys)

	return keys
}

// childPath returns the JSON path of the member of the object at path.
func childPath(path, key string) string {
	if isPlainKey(key) {
		return path + "." + key
	}

	return fmt.Sprintf("%s[%q]", path, key)
}
