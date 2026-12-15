package config

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"strconv"
)

func ignoredOfDocument(root map[string]any) []Ignored {
	root = withoutRetiredKeys(root)
	root = withoutLegacyExecutionTierKeys(root)
	return scanIgnored(root)
}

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

type jsonTree struct {
	kind   byte
	keys   []string
	attrs  map[string]*jsonTree
	elems  []*jsonTree
	leaf   json.RawMessage
	scalar any
}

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

		index, err := strconv.Atoi(head)
		if err != nil || index < 0 || index >= len(n.elems) || len(path) == 1 {
			return
		}
		n.elems[index].insertAt(path[1:], append(append([]string(nil), trail...), head), full, value)
	}
}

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

func (n *jsonTree) formatIndent() ([]byte, error) {
	var out bytes.Buffer
	if err := json.Indent(&out, n.render(nil), "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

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
