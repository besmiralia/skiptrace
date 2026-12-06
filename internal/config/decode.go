package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	formatJSON = "json"
	formatYAML = "yaml"
)

func detectFormat(path string, b []byte) (string, error) {
	raw := bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", errors.New("file is empty")
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		return formatJSON, nil
	case ".yaml", ".yml":
		return formatYAML, nil
	}
	switch bytes.TrimSpace(raw)[0] {
	case '{', '[':
		return formatJSON, nil
	default:
		return formatYAML, nil
	}
}

func decodeInto(format string, b []byte, dst any) error {
	b = bytes.TrimPrefix(b, []byte{0xEF, 0xBB, 0xBF})
	if len(bytes.TrimSpace(b)) == 0 {
		return errors.New("file is empty")
	}
	switch format {
	case formatJSON:
		return decodeJSON(b, dst)
	case formatYAML:
		v, err := yamlValue(b)
		if err != nil {
			return err
		}
		if _, ok := v.(map[string]any); !ok {
			return errors.New("must be a mapping")
		}
		jb, err := json.Marshal(v)
		if err != nil {
			return err
		}
		if err := decodeJSON(jb, dst); err != nil {
			return cleanYAMLTypeError(err)
		}
		return nil
	default:
		return fmt.Errorf("unknown config format %q", format)
	}
}

func cleanYAMLTypeError(err error) error {
	msg := strings.TrimPrefix(err.Error(), "json: ")
	if strings.Contains(msg, "cannot unmarshal bool") {
		msg += "; quote true and false when they are text"
	}
	return errors.New(msg)
}

func yamlValue(b []byte) (any, error) {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	var node yaml.Node
	if err := dec.Decode(&node); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("file is empty")
		}
		return nil, explainYAML(err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("multiple YAML documents are not allowed")
		}
		return nil, explainYAML(err)
	}
	if node.IsZero() {
		return nil, errors.New("file is empty")
	}
	return yamlNodeValue(&node)
}

func explainYAML(err error) error {
	msg := err.Error()
	if strings.Contains(msg, "did not find expected alphabetic") || strings.Contains(msg, "unknown anchor") {
		return fmt.Errorf("%s; quote a value that starts with * (\"**/target/**\")", msg)
	}
	return err
}

func yamlNodeValue(n *yaml.Node) (any, error) {
	if n.Kind == yaml.AliasNode || n.Alias != nil {
		return nil, fmt.Errorf("line %d: YAML aliases are not supported; quote a value that starts with *", n.Line)
	}
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) != 1 {
			return nil, errors.New("YAML document must contain one value")
		}
		return yamlNodeValue(n.Content[0])
	case yaml.MappingNode:
		if len(n.Content)%2 != 0 {
			return nil, fmt.Errorf("line %d: malformed mapping", n.Line)
		}
		out := make(map[string]any, len(n.Content)/2)
		seen := make(map[string]struct{}, len(n.Content)/2)
		for i := 0; i < len(n.Content); i += 2 {
			keyNode, valNode := n.Content[i], n.Content[i+1]
			if keyNode.Kind != yaml.ScalarNode {
				return nil, fmt.Errorf("line %d: mapping keys must be strings", keyNode.Line)
			}
			if keyNode.ShortTag() == "!!merge" || keyNode.Value == "<<" {
				return nil, fmt.Errorf("line %d: YAML merge keys are not supported", keyNode.Line)
			}
			key := keyNode.Value
			if _, ok := seen[key]; ok {
				return nil, fmt.Errorf("line %d: duplicate field %q", keyNode.Line, key)
			}
			seen[key] = struct{}{}
			val, err := yamlNodeValue(valNode)
			if err != nil {
				return nil, err
			}
			out[key] = val
		}
		return out, nil
	case yaml.SequenceNode:
		out := make([]any, len(n.Content))
		for i, child := range n.Content {
			val, err := yamlNodeValue(child)
			if err != nil {
				return nil, err
			}
			out[i] = val
		}
		return out, nil
	case yaml.ScalarNode:
		if n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
			return nil, fmt.Errorf("line %d: block scalars are not supported; use a quoted string", n.Line)
		}
		return yamlScalar(n)
	default:
		return nil, fmt.Errorf("line %d: unsupported YAML", n.Line)
	}
}

func yamlScalar(n *yaml.Node) (any, error) {
	switch n.ShortTag() {
	case "!!null":
		return nil, nil
	case "!!bool":
		switch n.Value {
		case "true", "True", "TRUE":
			return true, nil
		case "false", "False", "FALSE":
			return false, nil
		default:
			return nil, fmt.Errorf("line %d: invalid boolean %q", n.Line, n.Value)
		}
	case "!!int":
		return yamlInt(n)
	case "!!float":
		return yamlFloat(n)
	case "!!str", "!!timestamp":
		return n.Value, nil
	case "!!merge":
		return nil, fmt.Errorf("line %d: YAML merge keys are not supported", n.Line)
	default:
		return nil, fmt.Errorf("line %d: unsupported YAML tag %s", n.Line, n.ShortTag())
	}
}

func yamlInt(n *yaml.Node) (any, error) {
	plain := strings.ReplaceAll(n.Value, "_", "")
	if i, err := strconv.ParseInt(plain, 0, 64); err == nil {
		return i, nil
	}
	if u, err := strconv.ParseUint(plain, 0, 64); err == nil {
		return u, nil
	}
	return nil, fmt.Errorf("line %d: invalid integer %q", n.Line, n.Value)
}

func yamlFloat(n *yaml.Node) (any, error) {
	plain := strings.ReplaceAll(n.Value, "_", "")
	switch strings.ToLower(plain) {
	case ".nan", "+.nan", "-.nan", ".inf", "+.inf", "-.inf":
		return nil, fmt.Errorf("line %d: non-finite numbers are not supported", n.Line)
	}
	f, err := strconv.ParseFloat(plain, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return nil, fmt.Errorf("line %d: invalid number %q", n.Line, n.Value)
	}
	return f, nil
}
