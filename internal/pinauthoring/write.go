package pinauthoring

import (
	"bytes"
	"errors"
	"fmt"

	"gopkg.in/yaml.v3"

	"github.com/darkquasar/patronus/internal/pins"
)

// writePins returns the manifest document with the origin's `pins` block
// replaced (or appended) by the marked set. The edit works on the YAML node
// tree so comments, key order and scalar styles elsewhere survive.
func writePins(doc []byte, origin string, set pins.PinSet) ([]byte, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(doc, &root); err != nil {
		return nil, err
	}
	if root.Kind != yaml.DocumentNode || len(root.Content) != 1 || root.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("manifest is not a single YAML mapping document")
	}
	from := mappingValue(root.Content[0], "from")
	if from == nil || from.Kind != yaml.MappingNode {
		return nil, errors.New("manifest has no from mapping")
	}
	block := mappingValue(from, origin)
	if block == nil || block.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("manifest declares no %s origin block", origin)
	}
	var value yaml.Node
	if err := value.Encode(set); err != nil {
		return nil, err
	}
	if existing := mappingValue(block, "pins"); existing != nil {
		*existing = value
	} else {
		block.Content = append(block.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "pins"}, &value)
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&root); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// mappingValue returns the value node of key in a mapping node, or nil.
func mappingValue(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}
