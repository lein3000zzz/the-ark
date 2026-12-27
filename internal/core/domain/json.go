package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

var errNotObject = errors.New("not a JSON object")

// CleanObject returns a JSON object without spaces and without what a database cannot keep in
// one: characters of value zero and halves of a character.
func CleanObject(raw json.RawMessage) (json.RawMessage, error) {
	if !json.Valid(raw) {
		return nil, errNotObject
	}

	decoder := json.NewDecoder(bytes.NewReader(raw))
	// Numbers stay as they are written.
	decoder.UseNumber()

	var object map[string]any
	if err := decoder.Decode(&object); err != nil || object == nil {
		return nil, errNotObject
	}

	var out bytes.Buffer

	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)

	if err := encoder.Encode(withoutZeros(object)); err != nil {
		return nil, errNotObject
	}

	return bytes.TrimSpace(out.Bytes()), nil
}

func withoutZeros(value any) any {
	switch value := value.(type) {
	case string:
		return strings.ReplaceAll(value, "\x00", "")
	case []any:
		for i := range value {
			value[i] = withoutZeros(value[i])
		}

		return value
	case map[string]any:
		clean := make(map[string]any, len(value))
		for key, inner := range value {
			clean[strings.ReplaceAll(key, "\x00", "")] = withoutZeros(inner)
		}

		return clean
	default:
		return value
	}
}
