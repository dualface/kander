package board

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxPersonFieldBytes = 256

func personField(field, value string) (string, error) {
	if !utf8.ValidString(value) || strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	}) {
		return "", kanbanError("board.person_field_invalid", field, maxPersonFieldBytes)
	}
	value = strings.TrimSpace(value)
	if len(value) > maxPersonFieldBytes {
		return "", kanbanError("board.person_field_invalid", field, maxPersonFieldBytes)
	}
	return value, nil
}

func NormalizePersonField(field, value string) (string, error) {
	return personField(field, value)
}

func NormalizeAssignee(value string) (string, error) {
	return personField(FieldAssignee, value)
}
