// Package map2struct turns loosely-typed decoded data (map[string]interface{},
// typically from encoding/json) into a navigable tree of Nodes, and flattens
// that tree into CSV-style rows without a Go struct for every shape of input.
package map2struct

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// RootArrayKey is the sub-entity name FromJSON gives the elements of a
// top-level JSON array, e.g. `[{"id":1},{"id":2}]` is read as
// `{"items":[{"id":1},{"id":2}]}`.
const RootArrayKey = "items"

// Node is one object in the ingested data.
//
// Each key of the object lands in exactly one of three places:
//   - a field: a scalar (string, number, bool, null), stored as a string
//   - an array: a list of scalars, stored as []string
//   - a sub-entity: a nested object, or each object inside an array
//
// A key holding an array that mixes objects and scalars is both: the objects
// become sub-entities and the scalars become the array.
type Node struct {
	Name  string // key this node was found under; "root" for the top node
	Index int    // position among the sub-entities sharing its Name; 0 for the top node
	Root  *Node  // parent node; nil for the top node

	fields map[string]string
	arrays map[string][]string
	subs   map[string][]*Node
}

// New ingests m into a new top-level Node.
func New(m map[string]interface{}) *Node {
	n := &Node{}
	n.Ingest(m)
	return n
}

// FromJSON decodes a JSON object (or a top-level array, see RootArrayKey)
// into a new top-level Node. Numbers keep their exact text, so large IDs do
// not lose precision through float64.
func FromJSON(data []byte) (*Node, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	var v interface{}
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("map2struct: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("map2struct: unexpected data after top-level JSON value")
	}

	switch vv := v.(type) {
	case map[string]interface{}:
		return New(vv), nil
	case []interface{}:
		return New(map[string]interface{}{RootArrayKey: vv}), nil
	default:
		return nil, fmt.Errorf("map2struct: top-level JSON must be an object or array, got %T", v)
	}
}

// Ingest replaces n's contents with m. On a node with no Root, Name is set
// to "root".
func (n *Node) Ingest(m map[string]interface{}) {
	n.fields = make(map[string]string)
	n.arrays = make(map[string][]string)
	n.subs = make(map[string][]*Node)
	if n.Root == nil {
		n.Name = "root"
	}

	for key, v := range m {
		switch vv := normalize(v).(type) {
		case map[string]interface{}:
			n.addSub(key, vv)
		case []interface{}:
			values := n.ingestSlice(key, vv, []string{})
			// An array made only of objects lives in subs alone.
			if len(values) > 0 || len(n.subs[key]) == 0 {
				n.arrays[key] = values
			}
		default:
			n.fields[key] = scalar(vv)
		}
	}
}

// ingestSlice adds the objects in s as sub-entities under key and returns
// values with the scalars in s appended. Nested arrays are flattened.
func (n *Node) ingestSlice(key string, s []interface{}, values []string) []string {
	for _, v := range s {
		switch vv := normalize(v).(type) {
		case map[string]interface{}:
			n.addSub(key, vv)
		case []interface{}:
			values = n.ingestSlice(key, vv, values)
		default:
			values = append(values, scalar(vv))
		}
	}
	return values
}

func (n *Node) addSub(key string, m map[string]interface{}) {
	sub := &Node{Name: key, Index: len(n.subs[key]), Root: n}
	sub.Ingest(m)
	n.subs[key] = append(n.subs[key], sub)
}

// normalize converts containers that encoding/json never produces (typed
// maps and slices, pointers) into the generic forms Ingest understands, so
// hand-built input like map[string]int or []map[string]interface{} works.
func normalize(v interface{}) interface{} {
	switch v.(type) {
	case nil, string, bool, float64, json.Number, []byte,
		map[string]interface{}, []interface{}:
		return v
	}

	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Ptr, reflect.Interface:
		if rv.IsNil() {
			return nil
		}
		return normalize(rv.Elem().Interface())
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return v
		}
		if rv.IsNil() {
			return nil
		}
		m := make(map[string]interface{}, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			m[iter.Key().String()] = iter.Value().Interface()
		}
		return m
	case reflect.Slice, reflect.Array:
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			return nil
		}
		s := make([]interface{}, rv.Len())
		for i := range s {
			s[i] = rv.Index(i).Interface()
		}
		return s
	}
	return v
}

// scalar renders a non-container value as a string. JSON null becomes "NULL".
func scalar(v interface{}) string {
	switch vv := v.(type) {
	case nil:
		return "NULL"
	case string:
		return vv
	case []byte:
		return string(vv)
	case bool:
		return strconv.FormatBool(vv)
	case float64:
		return strconv.FormatFloat(vv, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(vv), 'f', -1, 32)
	case json.Number:
		return vv.String()
	default:
		return fmt.Sprint(vv)
	}
}

// Field returns the named scalar field, or "" if there is none.
func (n *Node) Field(name string) string {
	return n.fields[name]
}

// LookupField returns the named scalar field and whether it exists.
func (n *Node) LookupField(name string) (string, bool) {
	v, ok := n.fields[name]
	return v, ok
}

// Array returns the named array of scalars, or nil if there is none.
func (n *Node) Array(name string) []string {
	return n.arrays[name]
}

// Get returns the sub-entities stored under name, or nil if there are none.
// A nested object gives one Node; an array of objects gives one per object.
func (n *Node) Get(name string) []*Node {
	return n.subs[name]
}

// Fields returns the names of n's scalar fields, sorted.
func (n *Node) Fields() []string { return sortedKeys(n.fields) }

// Arrays returns the names of n's scalar arrays, sorted.
func (n *Node) Arrays() []string { return sortedKeys(n.arrays) }

// Subs returns the names of n's sub-entities, sorted.
func (n *Node) Subs() []string { return sortedKeys(n.subs) }

// String summarises n's own keys (not its descendants; see Paths for those).
func (n *Node) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "name: %s\n", n.Name)
	if n.Root != nil {
		fmt.Fprintf(&b, "parent: %s\n", n.Root.Name)
	}
	fmt.Fprintf(&b, "fields: %v\n", n.Fields())
	fmt.Fprintf(&b, "arrays: %v\n", n.Arrays())
	subs := n.Subs()
	for i, s := range subs {
		subs[i] = fmt.Sprintf("%s(%d)", s, len(n.subs[s]))
	}
	fmt.Fprintf(&b, "subs: %v\n", subs)
	return b.String()
}

// Print writes String() to stdout.
func (n *Node) Print() {
	fmt.Print(n.String())
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
