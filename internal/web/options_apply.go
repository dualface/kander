package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"unicode"
	"unicode/utf8"
)

const (
	optionMaxStringRunes = 256
	optionMaxChanges     = 200
)

type optionChange struct {
	ID    string          `json:"id"`
	Value json.RawMessage `json:"value"`
}

func optionInvalidValue(id, message string) error {
	return newStatusError(http.StatusBadRequest, "invalid_value", "option "+id+": "+message)
}

func decodeStrict(raw json.RawMessage, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return err
	}
	if decoder.More() {
		return errTrailingValue
	}
	return nil
}

var errTrailingValue = newStatusError(http.StatusBadRequest, "invalid_value", "trailing data after value")

func (f optionField) parse(raw json.RawMessage) (any, error) {
	if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, optionInvalidValue(f.ID, "value is required")
	}
	switch f.Type {
	case optionTypeBool:
		var value bool
		if err := decodeStrict(raw, &value); err != nil {
			return nil, optionInvalidValue(f.ID, "must be a boolean")
		}
		return value, nil
	case optionTypeEnum:
		var value string
		if err := decodeStrict(raw, &value); err != nil {
			return nil, optionInvalidValue(f.ID, "must be a string")
		}
		if !slices.ContainsFunc(f.Choices, func(choice optionChoice) bool { return choice.Value == value }) {
			return nil, optionInvalidValue(f.ID, "is not one of the allowed choices")
		}
		return value, nil
	case optionTypeString:
		var value string
		if err := decodeStrict(raw, &value); err != nil {
			return nil, optionInvalidValue(f.ID, "must be a string")
		}
		if utf8.RuneCountInString(value) > optionMaxStringRunes {
			return nil, optionInvalidValue(f.ID, "is too long")
		}
		if !utf8.ValidString(value) || slices.ContainsFunc([]rune(value), unicode.IsControl) {
			return nil, optionInvalidValue(f.ID, "contains control characters")
		}
		return value, nil
	case optionTypeInt:
		var value int
		if err := decodeStrict(raw, &value); err != nil {
			return nil, optionInvalidValue(f.ID, "must be an integer")
		}
		return value, nil
	}
	return nil, optionInvalidValue(f.ID, "has an unsupported type")
}
