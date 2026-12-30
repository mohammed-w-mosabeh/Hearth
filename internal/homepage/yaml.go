package homepage

import (
	"errors"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/mohammed-w-mosabeh/hearth/internal/lazyre"
)

// Files of other dashboards are untrusted YAML. They are read into this small
// tree under hard limits: size (the request's 1 MiB), depth, and the number
// of values after every alias is written out, so that a file of a few lines
// that unfolds to billions is refused before it does.

const (
	maxYAMLDepth = 24
	maxYAMLNodes = 50_000
	maxYAMLAlias = 200
)

type yval struct {
	kind byte // 's' a value, 'l' a list, 'm' a map in the file's order, 0 nothing
	s    string
	list []*yval
	keys []string
	m    map[string]*yval
}

var nothing = &yval{}

var (
	errYAMLSize = errors.New("the file unfolds to more than Hearth reads")
	errYAMLDeep = errors.New("the file is nested too deeply")
	yamlLineRe  = lazyre.New(`line (\d{1,7})`)
)

type yamlReader struct {
	nodes, aliases int
}

func readYAML(b []byte) (*yval, error) {
	if depthOf(b) > 200 {
		return nil, errYAMLDeep
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		// The parser's words can quote the file, and with it a key.
		if m := yamlLineRe.FindStringSubmatch(err.Error()); m != nil {
			return nil, fmt.Errorf("not YAML: look at line %s", m[1])
		}
		return nil, errors.New("not YAML")
	}
	if len(doc.Content) == 0 {
		return nothing, nil
	}
	r := &yamlReader{}
	return r.value(doc.Content[0], 0)
}

// depthOf is the deepest run of brackets, which the parser would follow by
// recursion before any limit here counts.
func depthOf(b []byte) int {
	deep, most := 0, 0
	for _, c := range b {
		switch c {
		case '[', '{':
			deep++
			most = max(most, deep)
		case ']', '}':
			deep = max(0, deep-1)
		}
	}
	return most
}

func (r *yamlReader) value(n *yaml.Node, depth int) (*yval, error) {
	if depth > maxYAMLDepth {
		return nil, errYAMLDeep
	}
	if r.nodes++; r.nodes > maxYAMLNodes {
		return nil, errYAMLSize
	}
	switch n.Kind {
	case yaml.AliasNode:
		if r.aliases++; r.aliases > maxYAMLAlias {
			return nil, errYAMLSize
		}
		return r.value(n.Alias, depth+1)
	case yaml.ScalarNode:
		if n.Tag == "!!null" {
			return nothing, nil
		}
		return &yval{kind: 's', s: n.Value}, nil
	case yaml.SequenceNode:
		v := &yval{kind: 'l'}
		for _, c := range n.Content {
			x, err := r.value(c, depth+1)
			if err != nil {
				return nil, err
			}
			v.list = append(v.list, x)
		}
		return v, nil
	case yaml.MappingNode:
		v := &yval{kind: 'm', m: map[string]*yval{}}
		var merged []*yval
		for i := 0; i+1 < len(n.Content); i += 2 {
			x, err := r.value(n.Content[i+1], depth+1)
			if err != nil {
				return nil, err
			}
			k := n.Content[i]
			if k.Kind != yaml.ScalarNode {
				continue
			}
			if k.Tag == "!!merge" {
				merged = append(merged, x)
				if x.kind == 'l' {
					merged = append(merged[:len(merged)-1], x.list...)
				}
				continue
			}
			v.set(k.Value, x)
		}
		for _, m := range merged {
			for _, k := range m.keys {
				if r.nodes++; r.nodes > maxYAMLNodes {
					return nil, errYAMLSize
				}
				if _, ok := v.m[k]; !ok {
					v.set(k, m.m[k])
				}
			}
		}
		return v, nil
	}
	return nothing, nil
}

func (v *yval) set(k string, x *yval) {
	if _, ok := v.m[k]; !ok {
		v.keys = append(v.keys, k)
	}
	v.m[k] = x
}

// at is a member of a map; of anything else it is nothing.
func (v *yval) at(k string) *yval {
	if x, ok := v.m[k]; ok {
		return x
	}
	return nothing
}

func (v *yval) str(k string) string { return strings.TrimSpace(v.at(k).s) }

func (v *yval) yes(k string) bool {
	switch strings.ToLower(v.str(k)) {
	case "true", "yes", "on", "1":
		return true
	}
	return false
}
