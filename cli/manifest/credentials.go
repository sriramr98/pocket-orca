package manifest

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// UpsertCredential adds or updates a credential entry in a Host Manifest YAML document
// while preserving existing comments and ordering. When data is empty, it initializes a
// version "1" manifest document.
func UpsertCredential(data []byte, cred Credential) ([]byte, error) {
	cred.Name = strings.TrimSpace(cred.Name)
	cred.Type = strings.TrimSpace(cred.Type)
	cred.Path = strings.TrimSpace(cred.Path)

	if !validEnvVarNamePattern.MatchString(cred.Name) {
		return nil, fmt.Errorf(`host manifest "credentials" entry %q must use a valid environment variable name`, cred.Name)
	}
	if !validCredentialTypes[cred.Type] {
		return nil, fmt.Errorf(`host manifest "credentials" entry %q has unknown type %q`, cred.Name, cred.Type)
	}
	if cred.Path == "" {
		return nil, fmt.Errorf(`host manifest "credentials" entry %q is missing required field "path"`, cred.Name)
	}

	if len(bytes.TrimSpace(data)) == 0 {
		data = []byte("version: \"1\"\n")
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse host manifest: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("host manifest root must be a YAML mapping")
	}

	root := doc.Content[0]
	credsNode := findMappingValue(root, "credentials")
	if credsNode == nil {
		credsNode = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		root.Content = append(root.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "credentials"},
			credsNode,
		)
	} else if credsNode.Kind == yaml.ScalarNode && credsNode.Tag == "!!null" {
		credsNode.Kind = yaml.SequenceNode
		credsNode.Tag = "!!seq"
		credsNode.Value = ""
		credsNode.Content = nil
	} else if credsNode.Kind != yaml.SequenceNode {
		return nil, errors.New(`host manifest "credentials" must be a YAML list`)
	}

	updated := false
	for _, item := range credsNode.Content {
		if item.Kind != yaml.MappingNode {
			continue
		}
		nameVal := findMappingValue(item, "name")
		if nameVal != nil && strings.TrimSpace(nameVal.Value) == cred.Name {
			if findMappingValue(item, "type") == nil {
				setMappingScalar(item, "type", cred.Type, yaml.DoubleQuotedStyle)
			}
			setMappingScalar(item, "path", cred.Path, yaml.DoubleQuotedStyle)
			updated = true
			break
		}
	}

	if !updated {
		entry := &yaml.Node{
			Kind: yaml.MappingNode,
			Tag:  "!!map",
		}
		setMappingScalar(entry, "name", cred.Name, yaml.DoubleQuotedStyle)
		setMappingScalar(entry, "type", cred.Type, yaml.DoubleQuotedStyle)
		setMappingScalar(entry, "path", cred.Path, yaml.DoubleQuotedStyle)
		credsNode.Content = append(credsNode.Content, entry)
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, fmt.Errorf("encode host manifest: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("close yaml encoder: %w", err)
	}

	if _, err := Parse(buf.Bytes()); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func findMappingValue(mapping *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

func setMappingScalar(mapping *yaml.Node, key, value string, style yaml.Style) {
	if existing := findMappingValue(mapping, key); existing != nil {
		existing.Kind = yaml.ScalarNode
		existing.Tag = "!!str"
		existing.Style = style
		existing.Value = value
		existing.Content = nil
		return
	}
	mapping.Content = append(mapping.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: style, Value: value},
	)
}
