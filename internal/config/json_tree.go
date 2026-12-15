package config

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"slices"
	"strconv"
)

func ignoredOfTree(tree *jsonTree) []Ignored {
	if tree == nil || tree.kind != '{' {
		return nil
	}
	target := tree
	if hasRetiredTreeKeys(target) || hasLegacyExecutionTierTreeKeys(target) {
		target = target.clone()
		dropRetiredTreeKeys(target)
		foldLegacyExecutionTierTreeKeys(target)
	}
	return scanIgnored(target.objectMap())
}

func ignoredOfFile(path string) []Ignored {
	data, err := readConfigBytes(path)
	if err != nil || data == nil {
		return nil
	}
	tree, err := parseJSONTree(data)
	if err != nil || tree.kind != '{' {
		return nil
	}
	return ignoredOfTree(tree)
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
		leaf, err := treeFromAny(item.Value)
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

func newObjectTree() *jsonTree {
	return &jsonTree{kind: '{', attrs: map[string]*jsonTree{}}
}

func newStringTree(s string) *jsonTree {
	leaf, _ := json.Marshal(s)
	return &jsonTree{leaf: leaf, scalar: s}
}

func treeFromValue(v any) (*jsonTree, error) {
	compact, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return parseJSONTree(compact)
}

func treeFromAny(v any) (*jsonTree, error) {
	switch typed := v.(type) {
	case nil:
		return &jsonTree{leaf: []byte("null"), scalar: nil}, nil
	case *jsonTree:
		if typed == nil {
			return &jsonTree{leaf: []byte("null"), scalar: nil}, nil
		}
		return typed.clone(), nil
	case map[string]any:
		if typed == nil {
			return &jsonTree{leaf: []byte("null"), scalar: nil}, nil
		}
		node := &jsonTree{
			kind:  '{',
			keys:  slices.Sorted(maps.Keys(typed)),
			attrs: make(map[string]*jsonTree, len(typed)),
		}
		for _, k := range node.keys {
			child, err := treeFromAny(typed[k])
			if err != nil {
				return nil, err
			}
			node.attrs[k] = child
		}
		return node, nil
	case []any:
		if typed == nil {
			return &jsonTree{leaf: []byte("null"), scalar: nil}, nil
		}
		node := &jsonTree{kind: '[', elems: make([]*jsonTree, len(typed))}
		for i, elem := range typed {
			child, err := treeFromAny(elem)
			if err != nil {
				return nil, err
			}
			node.elems[i] = child
		}
		return node, nil
	case []string:
		if typed == nil {
			return &jsonTree{leaf: []byte("null"), scalar: nil}, nil
		}
		node := &jsonTree{kind: '[', elems: make([]*jsonTree, len(typed))}
		for i, s := range typed {
			node.elems[i] = newStringTree(s)
		}
		return node, nil
	case string:
		return newStringTree(typed), nil
	case bool:
		if typed {
			return &jsonTree{leaf: []byte("true"), scalar: true}, nil
		}
		return &jsonTree{leaf: []byte("false"), scalar: false}, nil
	case json.Number:
		leaf, err := json.Marshal(typed)
		if err != nil {
			return nil, err
		}
		return &jsonTree{leaf: leaf, scalar: json.Number(leaf)}, nil
	case int:
		num := json.Number(strconv.Itoa(typed))
		return &jsonTree{leaf: []byte(num), scalar: num}, nil
	case int64:
		num := json.Number(strconv.FormatInt(typed, 10))
		return &jsonTree{leaf: []byte(num), scalar: num}, nil
	case float64:
		leaf, err := json.Marshal(typed)
		if err != nil {
			return nil, err
		}
		return &jsonTree{leaf: leaf, scalar: json.Number(leaf)}, nil
	default:
		return treeFromValue(v)
	}
}

func treeFromObject(obj map[string]any) (*jsonTree, error) {
	if obj == nil {
		return newObjectTree(), nil
	}
	return treeFromAny(obj)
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

func (n *jsonTree) objectMap() map[string]any {
	if n == nil || n.kind != '{' {
		return nil
	}
	return n.toAny().(map[string]any)
}

func (n *jsonTree) clone() *jsonTree {
	if n == nil {
		return nil
	}
	switch n.kind {
	case '{':
		out := &jsonTree{
			kind:  '{',
			keys:  slices.Clone(n.keys),
			attrs: make(map[string]*jsonTree, len(n.attrs)),
		}
		for _, k := range n.keys {
			out.attrs[k] = n.attrs[k].clone()
		}
		return out
	case '[':
		out := &jsonTree{kind: '[', elems: make([]*jsonTree, len(n.elems))}
		for i, elem := range n.elems {
			out.elems[i] = elem.clone()
		}
		return out
	default:
		return &jsonTree{leaf: slices.Clone(n.leaf), scalar: n.scalar}
	}
}

func (n *jsonTree) has(path ...string) bool {
	_, ok := n.get(path...)
	return ok
}

func (n *jsonTree) stringAt(path ...string) (string, bool) {
	node, ok := n.get(path...)
	if !ok {
		return "", false
	}
	s, ok := node.scalar.(string)
	return s, ok
}

func (n *jsonTree) setKey(key string, value *jsonTree) {
	if n == nil || n.kind != '{' {
		return
	}
	if _, exists := n.attrs[key]; !exists {
		n.keys = append(n.keys, key)
	}
	n.attrs[key] = value
}

func (n *jsonTree) setPath(value *jsonTree, path ...string) {
	if n == nil || n.kind != '{' || len(path) == 0 {
		return
	}
	cur := n
	for _, key := range path[:len(path)-1] {
		next, ok := cur.attrs[key]
		if !ok || next == nil || next.kind != '{' {
			next = newObjectTree()
			cur.setKey(key, next)
		}
		cur = next
	}
	cur.setKey(path[len(path)-1], value)
}

func (n *jsonTree) merge(overlay *jsonTree) *jsonTree {
	if n == nil || n.kind != '{' {
		if overlay == nil {
			return newObjectTree()
		}
		return overlay.clone()
	}
	out := n.clone()
	if overlay == nil || overlay.kind != '{' {
		return out
	}
	for _, key := range overlay.keys {
		ovChild := overlay.attrs[key]
		if ovChild != nil && ovChild.kind == '{' {
			if baseChild, ok := out.attrs[key]; ok && baseChild != nil && baseChild.kind == '{' {
				out.attrs[key] = baseChild.merge(ovChild)
				continue
			}
		}
		out.setKey(key, ovChild.clone())
	}
	return out
}

func (n *jsonTree) equal(other *jsonTree) bool {
	if n == nil || other == nil {
		return n == other
	}
	if n.kind != other.kind {
		return false
	}
	switch n.kind {
	case '{':
		if len(n.attrs) != len(other.attrs) {
			return false
		}
		for k, v := range n.attrs {
			ov, ok := other.attrs[k]
			if !ok || !v.equal(ov) {
				return false
			}
		}
		return true
	case '[':
		if len(n.elems) != len(other.elems) {
			return false
		}
		for i := range n.elems {
			if !n.elems[i].equal(other.elems[i]) {
				return false
			}
		}
		return true
	default:
		return n.scalar == other.scalar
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
	return n.renderWith(buf, false)
}

func (n *jsonTree) renderWith(buf []byte, sorted bool) []byte {
	switch n.kind {
	case '{':
		buf = append(buf, '{')
		keys := n.keys
		if sorted {
			keys = slices.Sorted(slices.Values(n.keys))
		}
		for i, key := range keys {
			if i > 0 {
				buf = append(buf, ',')
			}
			name, _ := json.Marshal(key)
			buf = append(buf, name...)
			buf = append(buf, ':')
			buf = n.attrs[key].renderWith(buf, sorted)
		}
		return append(buf, '}')
	case '[':
		buf = append(buf, '[')
		for i, elem := range n.elems {
			if i > 0 {
				buf = append(buf, ',')
			}
			buf = elem.renderWith(buf, sorted)
		}
		return append(buf, ']')
	}
	return append(buf, n.leaf...)
}

func (n *jsonTree) formatIndentWith(sorted bool) ([]byte, error) {
	var out bytes.Buffer
	if err := json.Indent(&out, n.renderWith(nil, sorted), "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

func (n *jsonTree) formatIndent() ([]byte, error) {
	return n.formatIndentWith(false)
}

func (n *jsonTree) formatCanonicalIndent() ([]byte, error) {
	return n.formatIndentWith(true)
}

func decodeJSON(data []byte) (any, error) {
	tree, err := parseJSONTree(data)
	if err != nil {
		return nil, err
	}
	return tree.toAny(), nil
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
	tree, err := treeFromValue(cfg)
	if err != nil {
		return nil, configErrorfWrap(err, "config.failed_to_read_config_2", err.Error())
	}
	obj := tree.objectMap()
	if obj == nil {
		return nil, configErrorf("config.config_root_must_be_a_json_object")
	}
	return obj, nil
}
