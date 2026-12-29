package document

import (
	"bytes"
	"encoding/json"
	"strings"
)

// NormalizeConnection fills missing web endpoints without reordering the edge,
// replacing handles, or interpreting nested plugin data as graph fields.
func NormalizeConnection(edge map[string]any) bool {
	changed := false
	for _, names := range [][3]string{{"fromNodeId", "from", "source"}, {"toNodeId", "to", "target"}} {
		for _, field := range names {
			value, _ := edge[field].(string)
			id := strings.TrimSpace(value)
			if id == "" {
				continue
			}
			if field != names[0] || id != value {
				edge[names[0]] = id
				changed = true
			}
			break
		}
	}
	return changed
}

// Preserve the original bytes for current documents and numeric precision for
// legacy edge metadata. Both sync baselines and responses need the same shape.
func WebConnections(raw json.RawMessage) (json.RawMessage, bool, error) {
	if !bytes.Contains(raw, []byte(`"from"`)) && !bytes.Contains(raw, []byte(`"source"`)) && !bytes.Contains(raw, []byte(`"target"`)) && !bytes.Contains(raw, []byte(`"to"`)) {
		return raw, false, nil
	}
	var edges []map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&edges); err != nil {
		return nil, false, err
	}
	changed := false
	for _, edge := range edges {
		if NormalizeConnection(edge) {
			changed = true
		}
	}
	if !changed {
		return raw, false, nil
	}
	encoded, err := json.Marshal(edges)
	return encoded, true, err
}
