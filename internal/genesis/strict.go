package genesis

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"unicode/utf8"
)

// strictUnmarshal decodes data into the struct v points to, and accepts only
// the exact shape of that struct. The standard decoder alone would take unknown
// or repeated keys, keys in another case, null, a missing field left at zero and
// invalid UTF-8, each of which lets a file say something other than what a
// reader of it sees.
func strictUnmarshal(data []byte, v any) error {
	if !utf8.Valid(data) {
		return errors.New("not valid UTF-8")
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	if err := checkShape(dec, reflect.TypeOf(v).Elem()); err != nil {
		return err
	}

	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after the value")
	}

	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("decode:\n%w", err)
	}

	return nil
}

// checkShape consumes one JSON value and checks it against t: an object for a
// struct, an array for a slice, a non-null scalar for anything else.
func checkShape(dec *json.Decoder, t reflect.Type) error {
	token, err := dec.Token()
	if err != nil {
		return fmt.Errorf("read token:\n%w", err)
	}

	switch t.Kind() {
	case reflect.Struct:
		return checkObject(dec, t, token)
	case reflect.Slice:
		return checkArray(dec, t.Elem(), token)
	}

	if _, isDelim := token.(json.Delim); isDelim || token == nil {
		return fmt.Errorf("want a value of type %s", t)
	}

	return nil
}

// checkArray consumes the elements of an array opened by token.
func checkArray(dec *json.Decoder, elem reflect.Type, token json.Token) error {
	if token != json.Delim('[') {
		return errors.New("want an array")
	}

	for i := 0; dec.More(); i++ {
		if err := checkShape(dec, elem); err != nil {
			return fmt.Errorf("element %d:\n%w", i, err)
		}
	}

	return closeValue(dec)
}

// checkObject consumes the members of an object opened by token: every field of
// t exactly once, under its exact name, and nothing else.
func checkObject(dec *json.Decoder, t reflect.Type, token json.Token) error {
	if token != json.Delim('{') {
		return errors.New("want an object")
	}

	missing := jsonFields(t)

	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return fmt.Errorf("read key:\n%w", err)
		}

		name, _ := key.(string)

		field, ok := missing[name]
		if !ok {
			return fmt.Errorf("unknown or repeated field %q", name)
		}
		delete(missing, name)

		if err := checkShape(dec, field); err != nil {
			return fmt.Errorf("field %q:\n%w", name, err)
		}
	}

	for name := range missing {
		return fmt.Errorf("missing field %q", name)
	}

	return closeValue(dec)
}

// closeValue consumes the closing delimiter of an array or an object.
func closeValue(dec *json.Decoder) error {
	if _, err := dec.Token(); err != nil {
		return fmt.Errorf("read closing delimiter:\n%w", err)
	}

	return nil
}

// jsonFields maps the JSON name of each exported field of t to its type.
func jsonFields(t reflect.Type) map[string]reflect.Type {
	fields := make(map[string]reflect.Type, t.NumField())

	for i := range t.NumField() {
		if field := t.Field(i); field.IsExported() {
			fields[field.Tag.Get("json")] = field.Type
		}
	}

	return fields
}
