// Package jsonschema generates JSON Schema (draft 2020-12) from Go types
// and validates JSON against the subset it generates. It is the helper
// protocol's contract (docs/specs/hissa-tabib.md, section 5.3): the Go
// types in package proto are the source, the schema files are generated
// and committed, and hearthd validates every helper reply against them.
//
// The subset: type, const, enum, pattern, maxLength, minimum, properties,
// required, additionalProperties (false or a schema), items, and $ref to
// "#/$defs/<name>". Anything else in a schema is refused when it is loaded,
// so a schema can never silently validate less than it says.
package jsonschema

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Draft is the dialect every generated document declares.
const Draft = "https://json-schema.org/draft/2020-12/schema"

// Schema is one schema node. Only the keywords of the subset exist; a
// pointer or nil slice means "absent".
type Schema struct {
	Schema      string             `json:"$schema,omitempty"`
	ID          string             `json:"$id,omitempty"`
	Title       string             `json:"title,omitempty"`
	Description string             `json:"description,omitempty"`
	Helpers     []string           `json:"x-hearth-helpers,omitempty"`
	Ref         string             `json:"$ref,omitempty"`
	Defs        map[string]*Schema `json:"$defs,omitempty"`
	Type        string             `json:"type,omitempty"`
	Const       *json.RawMessage   `json:"const,omitempty"`
	Enum        []string           `json:"enum,omitempty"`
	Pattern     string             `json:"pattern,omitempty"`
	MaxLength   *int               `json:"maxLength,omitempty"`
	Minimum     *int64             `json:"minimum,omitempty"`
	Properties  map[string]*Schema `json:"properties,omitempty"`
	Required    []string           `json:"required,omitempty"`
	// AdditionalProperties is false (closed object) or a schema for the
	// values of a map. Absent means any.
	AdditionalProperties *Additional `json:"additionalProperties,omitempty"`
	Items                *Schema     `json:"items,omitempty"`

	re *regexp.Regexp
}

// Additional is additionalProperties: either false or a schema.
type Additional struct {
	Closed bool
	Schema *Schema
}

func (a Additional) MarshalJSON() ([]byte, error) {
	if a.Closed {
		return []byte("false"), nil
	}
	return json.Marshal(a.Schema)
}

func (a *Additional) UnmarshalJSON(b []byte) error {
	if string(b) == "false" {
		a.Closed = true
		return nil
	}
	a.Schema = new(Schema)
	return strictUnmarshal(b, a.Schema)
}

// strictUnmarshal refuses keywords outside the subset.
func strictUnmarshal(b []byte, v any) error {
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// Parse loads a schema document, refusing keywords outside the subset and
// patterns that do not compile.
func Parse(b []byte) (*Schema, error) {
	var s Schema
	if err := strictUnmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("jsonschema: %w", err)
	}
	if err := s.compile(); err != nil {
		return nil, err
	}
	return &s, nil
}

func (s *Schema) compile() error {
	if s == nil {
		return nil
	}
	if s.Pattern != "" {
		re, err := regexp.Compile(s.Pattern)
		if err != nil {
			return fmt.Errorf("jsonschema: pattern %q: %w", s.Pattern, err)
		}
		s.re = re
	}
	for _, d := range s.Defs {
		if err := d.compile(); err != nil {
			return err
		}
	}
	for _, p := range s.Properties {
		if err := p.compile(); err != nil {
			return err
		}
	}
	if s.AdditionalProperties != nil {
		if err := s.AdditionalProperties.Schema.compile(); err != nil {
			return err
		}
	}
	return s.Items.compile()
}

// Def returns the definition name of a document, for validating against
// one part of it (a command's "args" or "result").
func (s *Schema) Def(name string) (*Schema, bool) {
	d, ok := s.Defs[name]
	return d, ok
}

// ValidateDef validates JSON b against definition name of document s.
func (s *Schema) ValidateDef(name string, b []byte) error {
	d, ok := s.Defs[name]
	if !ok {
		return fmt.Errorf("jsonschema: no definition %q", name)
	}
	return s.validateBytes(d, b)
}

// Validate validates JSON b against the root of document s.
func (s *Schema) Validate(b []byte) error { return s.validateBytes(s, b) }

func (s *Schema) validateBytes(node *Schema, b []byte) error {
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return fmt.Errorf("jsonschema: not JSON: %w", err)
	}
	if dec.More() {
		return errors.New("jsonschema: more than one JSON value")
	}
	return s.validate(node, v, "$", 0)
}

const maxDepth = 32

func (s *Schema) validate(n *Schema, v any, at string, depth int) error {
	if depth > maxDepth {
		return fmt.Errorf("%s: nested too deeply", at)
	}
	if n.Ref != "" {
		name, ok := strings.CutPrefix(n.Ref, "#/$defs/")
		d, found := s.Defs[name]
		if !ok || !found {
			return fmt.Errorf("%s: unresolvable $ref %q", at, n.Ref)
		}
		return s.validate(d, v, at, depth+1)
	}
	if n.Type != "" && !hasType(n.Type, v) {
		return fmt.Errorf("%s: not of type %s", at, n.Type)
	}
	if n.Const != nil {
		var want any
		dec := json.NewDecoder(strings.NewReader(string(*n.Const)))
		dec.UseNumber()
		if err := dec.Decode(&want); err != nil || !equal(want, v) {
			return fmt.Errorf("%s: not the constant %s", at, string(*n.Const))
		}
	}
	switch x := v.(type) {
	case string:
		if n.Enum != nil && !slices.Contains(n.Enum, x) {
			return fmt.Errorf("%s: not one of the allowed values", at)
		}
		if n.MaxLength != nil && utf8.RuneCountInString(x) > *n.MaxLength {
			return fmt.Errorf("%s: longer than %d", at, *n.MaxLength)
		}
		if n.re != nil && !n.re.MatchString(x) {
			return fmt.Errorf("%s: does not match %s", at, n.Pattern)
		}
	case json.Number:
		if n.Minimum != nil {
			f, err := x.Float64()
			if err != nil || f < float64(*n.Minimum) {
				return fmt.Errorf("%s: below %d", at, *n.Minimum)
			}
		}
	case map[string]any:
		for _, r := range n.Required {
			if _, ok := x[r]; !ok {
				return fmt.Errorf("%s: missing %q", at, r)
			}
		}
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys) // stable error messages
		for _, k := range keys {
			if p, ok := n.Properties[k]; ok {
				if err := s.validate(p, x[k], at+"."+k, depth+1); err != nil {
					return err
				}
				continue
			}
			if a := n.AdditionalProperties; a != nil {
				if a.Closed {
					return fmt.Errorf("%s: unknown field %q", at, k)
				}
				if err := s.validate(a.Schema, x[k], at+"."+k, depth+1); err != nil {
					return err
				}
			}
		}
	case []any:
		if n.Items != nil {
			for i, e := range x {
				if err := s.validate(n.Items, e, at+"["+strconv.Itoa(i)+"]", depth+1); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func hasType(t string, v any) bool {
	switch t {
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "null":
		return v == nil
	case "number":
		_, ok := v.(json.Number)
		return ok
	case "integer":
		n, ok := v.(json.Number)
		if !ok {
			return false
		}
		if _, err := n.Int64(); err == nil {
			return true
		}
		f, err := n.Float64()
		return err == nil && f == math.Trunc(f)
	}
	return false
}

func equal(a, b any) bool {
	ab, err1 := json.Marshal(a)
	bb, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && string(ab) == string(bb)
}

// For generates the schema of Go type t. Struct fields follow their json
// tags; a field without omitempty is required; objects are closed. A
// `schema:"k=v;k=v"` tag adds const, enum (a|b), pattern, maxLength,
// minimum or type. json.RawMessage is any JSON unless the tag gives a type.
func For(t reflect.Type) (*Schema, error) { return forType(t, "", 0) }

var rawType = reflect.TypeFor[json.RawMessage]()

func forType(t reflect.Type, tag string, depth int) (*Schema, error) {
	if depth > maxDepth {
		return nil, fmt.Errorf("jsonschema: %s nests too deeply", t)
	}
	s := &Schema{}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch {
	case t == rawType:
	case t.Kind() == reflect.String:
		s.Type = "string"
	case t.Kind() == reflect.Bool:
		s.Type = "boolean"
	case t.Kind() >= reflect.Int && t.Kind() <= reflect.Uint64:
		s.Type = "integer"
	case t.Kind() == reflect.Float32 || t.Kind() == reflect.Float64:
		s.Type = "number"
	case t.Kind() == reflect.Slice || t.Kind() == reflect.Array:
		s.Type = "array"
		it, err := forType(t.Elem(), "", depth+1)
		if err != nil {
			return nil, err
		}
		s.Items = it
	case t.Kind() == reflect.Map && t.Key().Kind() == reflect.String:
		s.Type = "object"
		v, err := forType(t.Elem(), "", depth+1)
		if err != nil {
			return nil, err
		}
		s.AdditionalProperties = &Additional{Schema: v}
	case t.Kind() == reflect.Struct:
		s.Type = "object"
		s.Properties = map[string]*Schema{}
		s.AdditionalProperties = &Additional{Closed: true}
		for f := range t.Fields() {
			if !f.IsExported() {
				continue
			}
			name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "-" {
				continue
			}
			if name == "" {
				name = f.Name
			}
			p, err := forType(f.Type, f.Tag.Get("schema"), depth+1)
			if err != nil {
				return nil, fmt.Errorf("%s.%s: %w", t.Name(), f.Name, err)
			}
			s.Properties[name] = p
			if !slices.Contains(strings.Split(opts, ","), "omitempty") {
				s.Required = append(s.Required, name)
			}
		}
		if len(s.Properties) == 0 {
			s.Properties = nil
		}
	default:
		return nil, fmt.Errorf("jsonschema: unsupported type %s", t)
	}
	if err := s.applyTag(tag); err != nil {
		return nil, fmt.Errorf("jsonschema: %s: %w", t, err)
	}
	return s, s.compile()
}

func (s *Schema) applyTag(tag string) error {
	if tag == "" {
		return nil
	}
	for kv := range strings.SplitSeq(tag, ";") {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			return fmt.Errorf("schema tag %q: want key=value", kv)
		}
		switch k {
		case "const":
			raw := json.RawMessage(v)
			if s.Type == "string" {
				b, _ := json.Marshal(v)
				raw = b
			} else if !json.Valid(raw) {
				return fmt.Errorf("const %q is not JSON", v)
			}
			s.Const = &raw
		case "enum":
			s.Enum = strings.Split(v, "|")
		case "pattern":
			s.Pattern = v
		case "type":
			s.Type = v
		case "maxLength":
			n, err := strconv.Atoi(v)
			if err != nil {
				return err
			}
			s.MaxLength = &n
		case "minimum":
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return err
			}
			s.Minimum = &n
		default:
			return fmt.Errorf("unknown schema tag key %q", k)
		}
	}
	return nil
}

// Marshal renders a schema document the way the committed files are
// written: indented, keys sorted, trailing newline.
func Marshal(s *Schema) ([]byte, error) {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}
