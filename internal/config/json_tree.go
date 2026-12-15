package config

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"strconv"
)

// ignoredOfDocument lists what this version ignores in a raw configuration
// document, tolerating invalid known values so that a document Validate rejects
// still has its unknown content reported and kept.
func ignoredOfDocument(root map[string]any) []Ignored {
	root = withoutRetiredKeys(root)
	root = withoutLegacyExecutionTierKeys(root)
	return scanIgnored(root)
}

// ignoredOfFile reads the config file at path and lists what this version ignores
// in it. A missing, unreadable, or non-object file has nothing to keep.
func ignoredOfFile(path string) []Ignored {
	data, err := readConfigBytes(path)
	if err != nil || data == nil {
		return nil
	}
	raw, err := decodeJSON(data)
	if err != nil {
		return nil
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	return ignoredOfDocument(obj)
}

// encodeConfigKeeping encodes cfg like encodeConfig and writes the ignored items
// back into the document, so a save does not lose what a newer version wrote. An
// item is placed only where its parent object already exists in the encoding, so a
// section the user removed does not come back. The exceptions are parents that exist
// only for the kept content (see mayCreate): the agents object and the agent entries
// and sections below it, the server, project, and host sections whose known keys are empty
// (the encoding omits them), and the legacy role object of models.review_roles that
// holds only unknown fields. An item whose key the encoding already has is skipped:
// the current value wins.
func encodeConfigKeeping(cfg *Config, items []Ignored) ([]byte, error) {
	if len(items) == 0 {
		return encodeConfig(cfg)
	}
	tree, err := encodeConfigKeepingTree(cfg, items)
	if err != nil {
		return nil, err
	}
	return tree.formatIndent()
}

// encodeConfigKeepingTree encodes cfg into an order-preserving jsonTree and
// inserts all ignored items. Callers that need to prune keys before formatting
// (such as Repair) edit the returned tree directly without re-decoding.
func encodeConfigKeepingTree(cfg *Config, items []Ignored) (*jsonTree, error) {
	tree, err := treeFromValue(cfg)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		leaf, err := treeFromValue(item.Value)
		if err != nil {
			return nil, err
		}
		tree.insert(item.Path, leaf)
	}
	return tree, nil
}

// jsonTree is a JSON value that keeps object key order, so unknown keys can be
// appended or legacy keys removed without reordering the remaining keys.
type jsonTree struct {
	kind   byte // '{', '[', or 0 for a scalar
	keys   []string
	attrs  map[string]*jsonTree
	elems  []*jsonTree
	leaf   json.RawMessage
	scalar any // decoded scalar value preserving json.Number for toAny()
}

// parseJSONTree decodes a single JSON document into an order-preserving tree
// with UseNumber() semantics and trailing-JSON rejection matching decodeJSON.
// Duplicate keys in an object keep the last value (matching encoding/json) and
// are deduplicated in keys while preserving first-seen order.
func parseJSONTree(data []byte) (*jsonTree, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	root, err := readJSONTree(dec)
	if err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, configErrorf("config.config_contains_trailing_json")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, configErrorf("config.config_contains_trailing_json")
	}
	return root, nil
}

// treeFromValue marshals v with default HTML escaping and parses it into a jsonTree.
func treeFromValue(v any) (*jsonTree, error) {
	compact, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return parseJSONTree(compact)
}

func readJSONTree(dec *json.Decoder) (*jsonTree, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch tok {
	case json.Delim('{'):
		node := &jsonTree{kind: '{', attrs: map[string]*jsonTree{}}
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key := keyTok.(string)
			child, err := readJSONTree(dec)
			if err != nil {
				return nil, err
			}
			if _, exists := node.attrs[key]; !exists {
				node.keys = append(node.keys, key)
			}
			node.attrs[key] = child
		}
		_, err := dec.Token()
		return node, err
	case json.Delim('['):
		node := &jsonTree{kind: '['}
		for dec.More() {
			child, err := readJSONTree(dec)
			if err != nil {
				return nil, err
			}
			node.elems = append(node.elems, child)
		}
		_, err := dec.Token()
		return node, err
	}
	leaf, err := json.Marshal(tok)
	return &jsonTree{leaf: leaf, scalar: tok}, err
}

// toAny converts the tree into standard decoded Go values (map[string]any,
// []any, string, bool, nil, json.Number), matching decodeJSON with UseNumber().
func (n *jsonTree) toAny() any {
	if n == nil {
		return nil
	}
	switch n.kind {
	case '{':
		out := make(map[string]any, len(n.attrs))
		for _, k := range n.keys {
			out[k] = n.attrs[k].toAny()
		}
		return out
	case '[':
		out := make([]any, len(n.elems))
		for i, elem := range n.elems {
			out[i] = elem.toAny()
		}
		return out
	default:
		return n.scalar
	}
}

// get walks object keys along path and returns the target node if present.
func (n *jsonTree) get(path ...string) (*jsonTree, bool) {
	cur := n
	for _, key := range path {
		if cur == nil || cur.kind != '{' {
			return nil, false
		}
		next, ok := cur.attrs[key]
		if !ok {
			return nil, false
		}
		cur = next
	}
	return cur, cur != nil
}

// insert places value at path. Missing parents are not created, except where the
// parent exists only because of what is kept: see mayCreate.
func (n *jsonTree) insert(path []string, value *jsonTree) {
	n.insertAt(path, nil, path, value)
}

func (n *jsonTree) insertAt(path, trail, full []string, value *jsonTree) {
	if len(path) == 0 {
		return
	}
	head := path[0]
	switch n.kind {
	case '{':
		if len(path) == 1 {
			if _, exists := n.attrs[head]; !exists {
				n.keys = append(n.keys, head)
				n.attrs[head] = value
			}
			return
		}
		next := append(append([]string(nil), trail...), head)
		child, exists := n.attrs[head]
		if !exists {
			if !mayCreate(next, full) {
				return
			}
			child = &jsonTree{kind: '{', attrs: map[string]*jsonTree{}}
			n.keys = append(n.keys, head)
			n.attrs[head] = child
		}
		child.insertAt(path[1:], next, full, value)
	case '[':
		// An array element has no key to add; only descend into it.
		index, err := strconv.Atoi(head)
		if err != nil || index < 0 || index >= len(n.elems) || len(path) == 1 {
			return
		}
		n.elems[index].insertAt(path[1:], append(append([]string(nil), trail...), head), full, value)
	}
}

// deleteKey removes every occurrence of key from an object node, preserving
// the relative order of the remaining keys even when duplicate keys existed.
func (n *jsonTree) deleteKey(key string) bool {
	if n == nil || n.kind != '{' {
		return false
	}
	if _, exists := n.attrs[key]; !exists {
		return false
	}
	delete(n.attrs, key)
	n.keys = slices.DeleteFunc(n.keys, func(k string) bool { return k == key })
	return true
}

// deletePath removes the leaf at path and, when pruneEmpty is true, removes
// ancestor object entries that become empty.
func (n *jsonTree) deletePath(pruneEmpty bool, path ...string) bool {
	if n == nil || n.kind != '{' || len(path) == 0 {
		return false
	}
	if len(path) == 1 {
		return n.deleteKey(path[0])
	}
	child, ok := n.attrs[path[0]]
	if !ok {
		return false
	}
	deleted := child.deletePath(pruneEmpty, path[1:]...)
	if deleted && pruneEmpty && child.kind == '{' && len(child.keys) == 0 {
		n.deleteKey(path[0])
	}
	return deleted
}

// render writes compact JSON.
func (n *jsonTree) render(buf []byte) []byte {
	switch n.kind {
	case '{':
		buf = append(buf, '{')
		for i, key := range n.keys {
			if i > 0 {
				buf = append(buf, ',')
			}
			name, _ := json.Marshal(key)
			buf = append(buf, name...)
			buf = append(buf, ':')
			buf = n.attrs[key].render(buf)
		}
		return append(buf, '}')
	case '[':
		buf = append(buf, '[')
		for i, elem := range n.elems {
			if i > 0 {
				buf = append(buf, ',')
			}
			buf = elem.render(buf)
		}
		return append(buf, ']')
	}
	return append(buf, n.leaf...)
}

// formatIndent renders the tree as 2-space indented JSON with a trailing newline,
// matching json.MarshalIndent(..., "", "  ") + "\n".
func (n *jsonTree) formatIndent() ([]byte, error) {
	var out bytes.Buffer
	if err := json.Indent(&out, n.render(nil), "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// decodeJSON decodes a single JSON value with UseNumber() and rejects trailing JSON.
func decodeJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var raw any
	if err := dec.Decode(&raw); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, configErrorf("config.config_contains_trailing_json")
	}
	return raw, nil
}

func asObject(raw any) (map[string]any, bool) {
	obj, ok := raw.(map[string]any)
	return obj, ok
}

// cloneRawValue deep-copies decoded JSON values (maps, []any, and []string).
func cloneRawValue(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		return cloneRawObjectDeep(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = cloneRawValue(item)
		}
		return out
	case []string:
		return slices.Clone(typed)
	default:
		return v
	}
}

func cloneRawObjectDeep(src map[string]any) map[string]any {
	out := make(map[string]any, len(src))
	for key, value := range src {
		out[key] = cloneRawValue(value)
	}
	return out
}

func cloneRawObject(src map[string]any) map[string]any {
	return cloneRawObjectDeep(src)
}

// deepMerge copies base and overlays src onto it: objects merge by key,
// scalars and arrays replace wholesale.
func deepMerge(base, overlay map[string]any) map[string]any {
	out := cloneRawObjectDeep(base)
	for key, value := range overlay {
		if overlayObj, ok := value.(map[string]any); ok {
			if baseObj, ok := out[key].(map[string]any); ok {
				out[key] = deepMerge(baseObj, overlayObj)
				continue
			}
		}
		out[key] = cloneRawValue(value)
	}
	return out
}

// DocumentFromConfig encodes a filled Config as a JSON object. In-memory
// sessions use this when no original document exists. Overlay save and Load
// must use LoadScopeDocument so missing optional sections stay missing.
func DocumentFromConfig(cfg *Config) (map[string]any, error) {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	encoded, err := json.Marshal(cfg)
	if err != nil {
		return nil, configErrorfWrap(err, "config.failed_to_read_config_2", err.Error())
	}
	raw, err := decodeJSON(encoded)
	if err != nil {
		return nil, err
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return nil, configErrorf("config.config_root_must_be_a_json_object")
	}
	return obj, nil
}
