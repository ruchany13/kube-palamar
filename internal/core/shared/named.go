package shared

import (
	"fmt"

	"gopkg.in/yaml.v3"
)

// Lists of named entries are YAML mappings (name -> settings) that keep the file's order; in JSON they
// are arrays whose entries carry a "name".

type named interface{ setName(string) }

// decodeNamed reads a mapping of name -> T in file order. An empty value (`name:`) is a zero T.
func decodeNamed[T any, PT interface {
	*T
	named
}](n *yaml.Node, what string) ([]T, error) {
	if n.Kind == yaml.ScalarNode && n.Tag == "!!null" {
		return nil, nil
	}
	if n.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("line %d: %s must be a mapping of name -> settings", n.Line, what)
	}
	var out []T
	for i := 0; i+1 < len(n.Content); i += 2 {
		var v T
		if val := n.Content[i+1]; !(val.Kind == yaml.ScalarNode && val.Tag == "!!null") {
			if err := val.Decode(&v); err != nil {
				return nil, err
			}
		}
		PT(&v).setName(n.Content[i].Value)
		out = append(out, v)
	}
	return out, nil
}

// encodeNamed writes entries as a mapping of name -> settings.
func encodeNamed[T any](list []T, name func(T) string) (*yaml.Node, error) {
	n := &yaml.Node{Kind: yaml.MappingNode}
	for _, e := range list {
		v := &yaml.Node{}
		if err := v.Encode(e); err != nil {
			return nil, err
		}
		n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: name(e)}, v)
	}
	return n, nil
}

func findNamed[T any](list []T, name string, get func(T) string) (T, bool) {
	for _, e := range list {
		if get(e) == name {
			return e, true
		}
	}
	var zero T
	return zero, false
}
