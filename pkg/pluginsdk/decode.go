package pluginsdk

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
)

// Decode reads a config or a secret into a struct and refuses fields that it does not have. What says which
// of the two it is. The error is an InvalidError and never quotes a value, which may be a credential in the
// wrong place.
func Decode(raw json.RawMessage, what string, into any) error {
	var given map[string]json.RawMessage
	if err := json.Unmarshal(raw, &given); err != nil {
		return Invalid("the %s must be an object", what)
	}

	// The decoder takes names in any case, and of two spellings the last one. Which that is changes when
	// the database puts them in another order.
	known := map[string]bool{}

	for field := range reflect.TypeOf(into).Elem().Fields() {
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		known[name] = true
	}

	for name := range given {
		if !known[name] {
			return Invalid("the %s has no field %q", what, name)
		}
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()

	err := decoder.Decode(into)
	if err == nil {
		if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
			return Invalid("the %s must be one object", what)
		}

		return nil
	}

	var mismatch *json.UnmarshalTypeError
	if errors.As(err, &mismatch) && mismatch.Field != "" {
		return Invalid("%q in the %s is of the wrong type", mismatch.Field, what)
	}

	return Invalid("the %s has something in it that is not expected there", what)
}
