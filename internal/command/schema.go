package command

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const SchemaVersion = 1

type SchemaField struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	Required    bool     `json:"required"`
	Values      []string `json:"values,omitempty"`
	Description string   `json:"description"`
}

type SchemaDocument struct {
	SchemaVersion int           `json:"schema_version"`
	Command       string        `json:"command"`
	RootType      string        `json:"root_type"`
	Fields        []SchemaField `json:"fields"`
	Schema        string        `json:"schema,omitempty"`
}

type MultiSchemaDocument struct {
	SchemaVersion int                       `json:"schema_version"`
	Command       string                    `json:"command"`
	Inputs        map[string]SchemaDocument `json:"inputs"`
}

type SchemaFieldMeta struct {
	Required    bool
	Values      []string
	Description string
}

type SchemaWalkRow struct {
	Name     string
	TypeName string
}

var (
	timeType       = reflect.TypeFor[time.Time]()
	rawMessageType = reflect.TypeFor[json.RawMessage]()
)

func WalkSchema(root reflect.Type) (string, []SchemaWalkRow) {
	t := derefSchema(root)
	var rows []SchemaWalkRow
	switch {
	case isTimeType(t):
		return "string", rows
	case isRawMessageType(t) || t.Kind() == reflect.Interface:
		return "any", rows
	case t.Kind() == reflect.Struct:
		walkSchemaStruct(t, "", &rows)
		return "object", rows
	case t.Kind() == reflect.Slice:
		elem := derefSchema(t.Elem())
		if elem.Kind() == reflect.Struct && !isTimeType(elem) {
			walkSchemaStruct(elem, "[]", &rows)
		}
		return "array", rows
	case t.Kind() == reflect.Map:
		rows = append(rows, SchemaWalkRow{Name: "<key>", TypeName: schemaTypeName(t.Elem())})
		elem := derefSchema(t.Elem())
		if elem.Kind() == reflect.Struct && !isTimeType(elem) {
			walkSchemaStruct(elem, "<key>", &rows)
		}
		return "map", rows
	default:
		return schemaTypeName(t), rows
	}
}

func walkSchemaStruct(t reflect.Type, prefix string, rows *[]SchemaWalkRow) {
	t = derefSchema(t)
	if t.Kind() != reflect.Struct || isTimeType(t) {
		return
	}
	for i := range t.NumField() {
		field := t.Field(i)
		tag := field.Tag.Get("json")
		if tag == "-" || field.Tag.Get("schema") == "-" {
			continue
		}
		if field.Anonymous {
			tagName, _, _ := strings.Cut(tag, ",")
			if tagName == "" {
				ft := derefSchema(field.Type)
				if ft.Kind() == reflect.Struct && !isTimeType(ft) {
					walkSchemaStruct(ft, prefix, rows)
					continue
				}
			}
		}
		if !field.IsExported() {
			continue
		}
		name, ok := jsonFieldName(field)
		if !ok {
			continue
		}
		path := name
		if prefix != "" {
			path = prefix + "." + name
		}
		*rows = append(*rows, SchemaWalkRow{Name: path, TypeName: schemaTypeName(field.Type)})
		ft := derefSchema(field.Type)
		if isTimeType(ft) || isRawMessageType(ft) {
			continue
		}
		switch ft.Kind() {
		case reflect.Struct:
			walkSchemaStruct(ft, path, rows)
		case reflect.Slice:
			elem := derefSchema(ft.Elem())
			if elem.Kind() == reflect.Struct && !isTimeType(elem) {
				walkSchemaStruct(elem, path+"[]", rows)
			}
		case reflect.Map:
			elem := derefSchema(ft.Elem())
			if elem.Kind() == reflect.Struct && !isTimeType(elem) {
				walkSchemaStruct(elem, path+".<key>", rows)
			}
		}
	}
}

func jsonFieldName(field reflect.StructField) (string, bool) {
	tag := field.Tag.Get("json")
	if tag == "" || tag == "-" {
		return "", false
	}
	name, _, _ := strings.Cut(tag, ",")
	if name == "" || name == "-" {
		return "", false
	}
	return name, true
}

func derefSchema(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

func isTimeType(t reflect.Type) bool { return t == timeType }

func isRawMessageType(t reflect.Type) bool { return t == rawMessageType }

func schemaTypeName(t reflect.Type) string {
	t = derefSchema(t)
	if isTimeType(t) {
		return "string"
	}
	if isRawMessageType(t) || t.Kind() == reflect.Interface {
		return "any"
	}
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "integer"
	case reflect.Float32, reflect.Float64:
		return "number"
	case reflect.Struct:
		return "object"
	case reflect.Slice:
		elem := derefSchema(t.Elem())
		switch {
		case isTimeType(elem) || elem.Kind() == reflect.String:
			return "array of string"
		case isRawMessageType(elem) || elem.Kind() == reflect.Interface:
			return "array of any"
		case elem.Kind() == reflect.Struct:
			return "array of object"
		default:
			return "array of " + schemaTypeName(elem)
		}
	case reflect.Map:
		elem := derefSchema(t.Elem())
		switch {
		case isTimeType(elem) || elem.Kind() == reflect.String:
			return "map of string to string"
		case elem.Kind() == reflect.Slice && derefSchema(elem.Elem()).Kind() == reflect.String:
			return "map of string to array of string"
		case isRawMessageType(elem) || elem.Kind() == reflect.Interface:
			return "map of string to any"
		case elem.Kind() == reflect.Struct:
			return "map of string to object"
		default:
			return "map of string to " + schemaTypeName(elem)
		}
	default:
		return t.Kind().String()
	}
}

func BuildSchema(commandName string, root reflect.Type, docs map[string]SchemaFieldMeta) (SchemaDocument, error) {
	rootType, rows := WalkSchema(root)
	seen := make(map[string]bool, len(rows))
	fields := make([]SchemaField, 0, len(rows))
	for _, row := range rows {
		seen[row.Name] = true
		meta, ok := docs[row.Name]
		if !ok {
			return SchemaDocument{}, fmt.Errorf("schema %s: undocumented field %q", commandName, row.Name)
		}
		if strings.TrimSpace(meta.Description) == "" {
			return SchemaDocument{}, fmt.Errorf("schema %s: empty description for field %q", commandName, row.Name)
		}
		fields = append(fields, SchemaField{
			Name:        row.Name,
			Type:        row.TypeName,
			Required:    meta.Required,
			Values:      slices.Clone(meta.Values),
			Description: meta.Description,
		})
	}
	for _, name := range slices.Sorted(maps.Keys(docs)) {
		if !seen[name] {
			return SchemaDocument{}, fmt.Errorf("schema %s: extra documented field %q", commandName, name)
		}
	}
	return SchemaDocument{
		SchemaVersion: SchemaVersion,
		Command:       commandName,
		RootType:      rootType,
		Fields:        fields,
	}, nil
}

func RenderSchemaText(doc SchemaDocument) string {
	var b strings.Builder
	fmt.Fprintf(&b, "command: %s\nroot_type: %s\n", doc.Command, doc.RootType)
	renderSchemaFields(&b, doc.Fields)
	return b.String()
}

func RenderMultiSchemaText(doc MultiSchemaDocument) string {
	var b strings.Builder
	fmt.Fprintf(&b, "command: %s\n", doc.Command)
	for _, key := range slices.Sorted(maps.Keys(doc.Inputs)) {
		input := doc.Inputs[key]
		fmt.Fprintf(&b, "\ninput: %s\nroot_type: %s\n", key, input.RootType)
		renderSchemaFields(&b, input.Fields)
	}
	return b.String()
}

func renderSchemaFields(b *strings.Builder, fields []SchemaField) {
	for _, f := range fields {
		required := "no"
		if f.Required {
			required = "yes"
		}
		fmt.Fprintf(b, "\nfield: %s\nrequired: %s\ntype: %s\n", f.Name, required, f.Type)
		if len(f.Values) > 0 {
			fmt.Fprintf(b, "values: %s\n", strings.Join(f.Values, " | "))
		}
		fmt.Fprintf(b, "description: %s\n", f.Description)
	}
}

func PrintSchema(doc SchemaDocument) int {
	if JSON() {
		return Result(doc)
	}
	fmt.Print(RenderSchemaText(doc))
	return 0
}

func PrintMultiSchema(doc MultiSchemaDocument) int {
	if JSON() {
		return Result(doc)
	}
	fmt.Print(RenderMultiSchemaText(doc))
	return 0
}

func SchemaUsage(c *cobra.Command, args []string, allowedFlags ...string) error {
	if len(args) > 0 {
		return Args(0, 0)(c, args)
	}
	var conflict string
	c.Flags().Visit(func(f *pflag.Flag) {
		if conflict != "" {
			return
		}
		switch f.Name {
		case "schema", "json", "lang", "help":
			return
		}
		if slices.Contains(allowedFlags, f.Name) {
			return
		}
		conflict = f.Name
	})
	if conflict != "" {
		return Usage("cli.error_flags_exclusive", "--schema, --"+conflict)
	}
	return nil
}

func ParseSchemaValues(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var values []string
	for part := range strings.SplitSeq(raw, "|") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			values = append(values, trimmed)
		}
	}
	return values
}
