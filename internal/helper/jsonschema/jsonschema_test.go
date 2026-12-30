package jsonschema

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

type inner struct {
	Name string `json:"name" schema:"pattern=^[a-z]+$;maxLength=8"`
}

type sample struct {
	Kind   string            `json:"kind" schema:"enum=a|b"`
	N      int               `json:"n" schema:"minimum=1"`
	V      int               `json:"v" schema:"const=1"`
	Opt    *bool             `json:"opt,omitempty"`
	List   []inner           `json:"list,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`
	Any    json.RawMessage   `json:"any,omitempty"`
	Obj    json.RawMessage   `json:"obj,omitempty" schema:"type=object"`
	Skip   string            `json:"-"`
}

func gen(t *testing.T) *Schema {
	t.Helper()
	s, err := For(reflect.TypeFor[sample]())
	if err != nil {
		t.Fatal(err)
	}
	b, err := Marshal(&Schema{Defs: map[string]*Schema{"x": s}})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := Parse(b) // round trip through the committed form
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestGenerateAndValidate(t *testing.T) {
	doc := gen(t)
	ok := `{"kind":"a","n":2,"v":1,"list":[{"name":"abc"}],"labels":{"k":"v"},"any":[1],"obj":{}}`
	if err := doc.ValidateDef("x", []byte(ok)); err != nil {
		t.Fatalf("valid: %v", err)
	}
	for name, bad := range map[string]string{
		"enum":           `{"kind":"c","n":2,"v":1}`,
		"minimum":        `{"kind":"a","n":0,"v":1}`,
		"const":          `{"kind":"a","n":2,"v":2}`,
		"required":       `{"kind":"a","n":2}`,
		"closed object":  `{"kind":"a","n":2,"v":1,"Skip":"x"}`,
		"type":           `{"kind":"a","n":"2","v":1}`,
		"integer":        `{"kind":"a","n":2.5,"v":1}`,
		"items pattern":  `{"kind":"a","n":2,"v":1,"list":[{"name":"ABC"}]}`,
		"items length":   `{"kind":"a","n":2,"v":1,"list":[{"name":"abcdefghi"}]}`,
		"items closed":   `{"kind":"a","n":2,"v":1,"list":[{"name":"a","x":1}]}`,
		"map values":     `{"kind":"a","n":2,"v":1,"labels":{"k":1}}`,
		"raw typed":      `{"kind":"a","n":2,"v":1,"obj":[]}`,
		"pointer type":   `{"kind":"a","n":2,"v":1,"opt":"yes"}`,
		"not an object":  `[]`,
		"trailing value": `{"kind":"a","n":2,"v":1} {}`,
	} {
		if err := doc.ValidateDef("x", []byte(bad)); err == nil {
			t.Errorf("%s: accepted %s", name, bad)
		}
	}
}

func TestParseRefusesKeywordsOutsideTheSubset(t *testing.T) {
	for _, s := range []string{
		`{"type":"object","oneOf":[]}`,
		`{"type":"string","format":"email"}`,
		`{"properties":{"a":{"if":{}}}}`,
		`{"additionalProperties":{"not":{}}}`,
		`{"type":"string","pattern":"("}`,
	} {
		if _, err := Parse([]byte(s)); err == nil {
			t.Errorf("parsed %s", s)
		}
	}
}

func TestRef(t *testing.T) {
	doc, err := Parse([]byte(`{"$defs":{"a":{"type":"string"},"b":{"$ref":"#/$defs/a"},"c":{"$ref":"http://x/a"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.ValidateDef("b", []byte(`"x"`)); err != nil {
		t.Fatal(err)
	}
	if err := doc.ValidateDef("b", []byte(`1`)); err == nil {
		t.Fatal("ref not followed")
	}
	if err := doc.ValidateDef("c", []byte(`"x"`)); err == nil {
		t.Fatal("remote ref accepted")
	}
}

func TestDepthBound(t *testing.T) {
	doc, err := Parse([]byte(`{"$defs":{"loop":{"$ref":"#/$defs/loop"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := doc.ValidateDef("loop", []byte(`1`)); err == nil || !strings.Contains(err.Error(), "deeply") {
		t.Fatalf("loop: %v", err)
	}
}

func TestUnsupportedTypes(t *testing.T) {
	type bad struct {
		C chan int `json:"c"`
	}
	if _, err := For(reflect.TypeFor[bad]()); err == nil {
		t.Fatal("chan accepted")
	}
	type tag struct {
		S string `json:"s" schema:"bogus=1"`
	}
	if _, err := For(reflect.TypeFor[tag]()); err == nil {
		t.Fatal("unknown tag key accepted")
	}
}
