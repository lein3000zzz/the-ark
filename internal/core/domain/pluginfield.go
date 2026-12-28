package domain

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"unicode/utf8"
)

const maxFieldText = 4000

// PluginFieldType is what goes into a field, and how a form asks for it.
type PluginFieldType string

// What can go into a field.
const (
	FieldString   PluginFieldType = "string"
	FieldNumber   PluginFieldType = "number"
	FieldBoolean  PluginFieldType = "boolean"
	FieldURL      PluginFieldType = "url"
	FieldSelect   PluginFieldType = "select"
	FieldSecret   PluginFieldType = "secret"
	FieldTextarea PluginFieldType = "textarea"
	FieldJSON     PluginFieldType = "json"
)

// PluginField describes a field well enough to make a form of it. Whether what is entered makes sense
// is up to the plugin.
type PluginField struct {
	Key         string          `json:"key" pattern:"^[a-z][a-z0-9_]{0,63}$"`
	Label       string          `json:"label"`
	Type        PluginFieldType `json:"type" enum:"string,number,boolean,url,select,secret,textarea,json"`
	Required    bool            `json:"required"`
	Default     any             `json:"default,omitempty" doc:"What it is unless something else is entered"`
	Help        string          `json:"help,omitempty"`
	Options     []FieldOption   `json:"options,omitempty" nullable:"false" doc:"For a select"`
	Placeholder string          `json:"placeholder,omitempty"`
	// Secret is for a credential. The rest of a secret is stored encrypted as well, but is no more than
	// the name of one: it may be a part of what a system answers, such as who started a task.
	Secret bool `json:"secret" doc:"Whether it is a credential"`
}

// FieldOption is one of the values of a select.
type FieldOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

func normalizeFields(fields []PluginField, what string) ([]PluginField, error) {
	if len(fields) > maxPluginFields {
		return nil, Invalid("%s has more than %d fields", what, maxPluginFields)
	}

	known := make([]PluginField, 0, len(fields))

	for _, field := range fields {
		if !fieldKey.MatchString(field.Key) || slices.ContainsFunc(known, func(other PluginField) bool { return other.Key == field.Key }) {
			return nil, Invalid("%q is not the name of a field of %s, or there twice", field.Key, what)
		}

		var err error
		if field.Label, field.Help, err = titled("the field "+field.Key, field.Label, field.Help); err != nil {
			return nil, err
		}

		if field.Placeholder, err = pluginText(field.Placeholder, "the placeholder of "+field.Key); err != nil {
			return nil, err
		}

		switch field.Type {
		case FieldString, FieldNumber, FieldBoolean, FieldURL, FieldTextarea, FieldJSON:
		case FieldSecret:
			field.Secret = true
		case FieldSelect:
			if len(field.Options) == 0 || len(field.Options) > maxFieldOptions {
				return nil, Invalid("the field %q must have 1 to %d options", field.Key, maxFieldOptions)
			}
		default:
			return nil, Invalid("the field %q is of the unknown type %q", field.Key, field.Type)
		}

		field.Options = slices.Clone(field.Options)

		if field.Default != nil {
			if err := field.Check(field.Default); err != nil {
				return nil, InvalidIn("the default", err)
			}
		}

		known = append(known, field)
	}

	return known, nil
}

// Check says what is wrong with a value for the field, as it comes out of JSON.
func (f PluginField) Check(value any) error {
	wrong := func(what string) error { return Invalid("%s must be %s", f.Key, what) }

	if f.Type == FieldJSON {
		if _, err := json.Marshal(value); err != nil {
			return wrong("JSON")
		}

		return nil
	}

	switch f.Type {
	case FieldBoolean:
		if _, ok := value.(bool); !ok {
			return wrong("true or false")
		}

		return nil
	case FieldNumber:
		if number, ok := numberOf(value); !ok || !finite(number) {
			return wrong("a number")
		}

		return nil
	default:
	}

	text, ok := value.(string)
	if !ok || utf8.RuneCountInString(text) > maxFieldText || !utf8.ValidString(text) {
		return wrong("a text that is not too long")
	}

	switch {
	case f.Type == FieldTextarea:
		if strings.Contains(text, "\x00") {
			return wrong("a text")
		}
	case !cleanLine(text):
		return wrong("on one line")
	case f.Type == FieldURL && text != "":
		if _, err := NormalizeLink(text); err != nil {
			return InvalidIn(f.Key, err)
		}
	case f.Type == FieldSelect:
		if !slices.ContainsFunc(f.Options, func(option FieldOption) bool { return option.Value == text }) {
			return wrong("one of the options")
		}
	}

	return nil
}

func numberOf(value any) (float64, bool) {
	switch value := value.(type) {
	case float64:
		return value, true
	case int:
		return float64(value), true
	case int64:
		return float64(value), true
	case json.Number:
		number, err := value.Float64()

		return number, err == nil
	default:
		return 0, false
	}
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }
