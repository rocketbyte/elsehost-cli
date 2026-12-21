// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package manifest

import (
	"bytes"
	"fmt"

	"go.yaml.in/yaml/v4"
)

// UseCompose rewrites manifest content so that it runs a Compose file instead
// of its services. Everything else, including comments outside the services
// section, is kept.
func UseCompose(content []byte, composeFile string) ([]byte, error) {
	var root yaml.Node
	if err := yaml.Load(content, &root); err != nil {
		return nil, fmt.Errorf("unable to read %s: %w", DisplayName, err)
	}
	document := documentContent(&root)
	if document == nil || document.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s isn't a manifest", DisplayName)
	}

	// Replace the services entry with the compose entry, in place, so that
	// the file keeps its order.
	replaced := false
	for i := 0; i+1 < len(document.Content); i += 2 {
		key := document.Content[i]
		switch key.Value {
		case "compose":
			return nil, fmt.Errorf("%s already runs a Compose file", DisplayName)
		case "services":
			comment := key.HeadComment
			document.Content[i] = &yaml.Node{Kind: yaml.ScalarNode, Value: "compose", HeadComment: comment}
			document.Content[i+1] = &yaml.Node{Kind: yaml.ScalarNode, Value: composeFile,
				LineComment: "# created by \"eh eject\" from the services listed here before"}
			replaced = true
		}
	}
	if !replaced {
		return nil, fmt.Errorf("%s has no services to eject", DisplayName)
	}

	var out bytes.Buffer
	encoder := yaml.NewEncoder(&out)
	encoder.SetIndent(2)
	if err := encoder.Encode(&root); err != nil {
		return nil, fmt.Errorf("unable to write %s: %w", DisplayName, err)
	}
	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("unable to write %s: %w", DisplayName, err)
	}
	return out.Bytes(), nil
}
