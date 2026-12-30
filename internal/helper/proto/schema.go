package proto

import (
	"embed"
	"fmt"
	"reflect"
	"sync"

	"github.com/mohammed-w-mosabeh/hearth/internal/helper/jsonschema"
)

// schemaFS holds the committed schema files, written by `go generate`
// (gen/) from the types in this package. TestSchemasUpToDate fails when
// they drift.
//
//go:embed schema/*.json
var schemaFS embed.FS

// EnvelopeSchema is the file name of the envelope document.
const EnvelopeSchema = "envelope.json"

// GenerateSchemas renders every schema document from the Go types: the
// envelope (request, response, error, event) and one document per command
// with its "args" and "result" definitions. Keys are file names.
func GenerateSchemas() (map[string][]byte, error) {
	out := map[string][]byte{}
	env := &jsonschema.Schema{
		Schema:      jsonschema.Draft,
		ID:          "urn:hearth:helper:envelope",
		Title:       "envelope",
		Description: "Hearth helper protocol v1: one JSON object per line, at most 64 KiB.",
		Defs:        map[string]*jsonschema.Schema{},
	}
	for name, v := range map[string]any{"request": Request{}, "response": Response{}, "error": Error{}, "event": Event{}} {
		s, err := jsonschema.For(reflect.TypeOf(v))
		if err != nil {
			return nil, err
		}
		env.Defs[name] = s
	}
	b, err := jsonschema.Marshal(env)
	if err != nil {
		return nil, err
	}
	out[EnvelopeSchema] = b
	for _, c := range Commands {
		args, err := jsonschema.For(reflect.TypeOf(c.Args))
		if err != nil {
			return nil, fmt.Errorf("%s args: %w", c.Name, err)
		}
		res, err := jsonschema.For(reflect.TypeOf(c.Result))
		if err != nil {
			return nil, fmt.Errorf("%s result: %w", c.Name, err)
		}
		doc := &jsonschema.Schema{
			Schema:      jsonschema.Draft,
			ID:          "urn:hearth:helper:" + c.Name,
			Title:       c.Name,
			Description: c.Doc,
			Helpers:     c.Helpers,
			Defs:        map[string]*jsonschema.Schema{"args": args, "result": res},
		}
		b, err := jsonschema.Marshal(doc)
		if err != nil {
			return nil, err
		}
		out[c.Name+".json"] = b
	}
	for _, e := range Events {
		data, err := jsonschema.For(reflect.TypeOf(e.Data))
		if err != nil {
			return nil, fmt.Errorf("%s data: %w", e.Name, err)
		}
		doc := &jsonschema.Schema{
			Schema:      jsonschema.Draft,
			ID:          "urn:hearth:helper:event:" + e.Name,
			Title:       e.Name,
			Description: e.Doc,
			Helpers:     e.Helpers,
			Defs:        map[string]*jsonschema.Schema{"data": data},
		}
		b, err := jsonschema.Marshal(doc)
		if err != nil {
			return nil, err
		}
		out[EventSchemaFile(e.Name)] = b
	}
	return out, nil
}

// EventSchemaFile is the file name of an event's schema document.
func EventSchemaFile(name string) string { return "event." + name + ".json" }

// CommittedSchemas returns the schema files as committed (embedded).
func CommittedSchemas() (map[string][]byte, error) {
	ents, err := schemaFS.ReadDir("schema")
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{}
	for _, e := range ents {
		b, err := schemaFS.ReadFile("schema/" + e.Name())
		if err != nil {
			return nil, err
		}
		out[e.Name()] = b
	}
	return out, nil
}

var (
	loadOnce sync.Once
	loaded   map[string]*jsonschema.Schema
	loadErr  error
)

// Schemas returns the committed schema documents, parsed, by file name.
// hearthd validates helper replies against these, not against its own Go
// types, so the contract holds even if the types drift.
func Schemas() (map[string]*jsonschema.Schema, error) {
	loadOnce.Do(func() {
		files, err := CommittedSchemas()
		if err != nil {
			loadErr = err
			return
		}
		loaded = map[string]*jsonschema.Schema{}
		for name, b := range files {
			s, err := jsonschema.Parse(b)
			if err != nil {
				loadErr = fmt.Errorf("schema %s: %w", name, err)
				return
			}
			loaded[name] = s
		}
	})
	return loaded, loadErr
}
