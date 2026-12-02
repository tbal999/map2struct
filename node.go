// Package map2struct turns loosely-typed decoded data (map[string]any,
// typically from encoding/json) into a navigable tree of Nodes, and flattens
// that tree into CSV-style rows without a Go struct for every shape of input.
package map2struct

import (
	"bytes"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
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
func New(m map[string]any) *Node {
	n := &Node{}
	n.Ingest(m)
	return n
}

// FromJSON decodes a JSON object (or a top-level array, see RootArrayKey)
// into a new top-level Node. Numbers keep their exact text, so large IDs do
// not lose precision through float64.
func FromJSON(data []byte) (*Node, error) {
	v, err := decodeJSON(data)
	if err != nil {
		return nil, err
	}
	return FromAny(v)
}

// FromAny ingests any Go value into a new top-level Node:
//   - a map with string keys, or a struct, becomes the top node
//   - a slice or array becomes sub-entities under RootArrayKey
//   - []byte or json.RawMessage is decoded as JSON, as FromJSON does
//
// Pointers are followed. Structs, anywhere in v, are converted through
// encoding/json, so json tags, omitempty and custom marshalers apply.
// Anything else (a lone string or number, a nil map) is an error.
func FromAny(v any) (*Node, error) {
	switch b := v.(type) {
	case []byte:
		return FromJSON(b)
	case json.RawMessage:
		return FromJSON(b)
	}

	switch vv := normalize(v).(type) {
	case map[string]any:
		if vv != nil {
			return New(vv), nil
		}
	case []any:
		return New(map[string]any{RootArrayKey: vv}), nil
	}
	return nil, fmt.Errorf("map2struct: top level must be an object, map, struct, array or slice, got %T", v)
}

// decodeJSON decodes exactly one JSON value, keeping numbers as json.Number.
func decodeJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("map2struct: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("map2struct: unexpected data after top-level JSON value")
	}
	return v, nil
}

// Ingest replaces n's contents with m. On a node with no Root, Name is set
// to "root".
func (n *Node) Ingest(m map[string]any) {
	n.fields = make(map[string]string)
	n.arrays = make(map[string][]string)
	n.subs = make(map[string][]*Node)
	if n.Root == nil {
		n.Name = "root"
	}

	for key, v := range m {
		switch vv := normalize(v).(type) {
		case map[string]any:
			n.addSub(key, vv)
		case []any:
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
func (n *Node) ingestSlice(key string, s []any, values []string) []string {
	for _, v := range s {
		switch vv := normalize(v).(type) {
		case map[string]any:
			n.addSub(key, vv)
		case []any:
			values = n.ingestSlice(key, vv, values)
		default:
			values = append(values, scalar(vv))
		}
	}
	return values
}

func (n *Node) addSub(key string, m map[string]any) {
	sub := &Node{Name: key, Index: len(n.subs[key]), Root: n}
	sub.Ingest(m)
	n.subs[key] = append(n.subs[key], sub)
}

// normalize converts values encoding/json never produces (typed maps and
// slices, pointers, structs) into the generic forms Ingest understands, so
// hand-built input like map[string]int or []MyStruct works.
func normalize(v any) any {
	switch v.(type) {
	case nil, string, bool, float64, json.Number, []byte,
		map[string]any, []any:
		return v
	case json.Marshaler, encoding.TextMarshaler:
		// time.Time, net.IP, json.RawMessage, ...: let them render themselves.
		return viaJSON(v)
	}

	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface:
		if rv.IsNil() {
			return nil
		}
		return normalize(rv.Elem().Interface())
	case reflect.Struct:
		return viaJSON(v)
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return viaJSON(v) // int and TextMarshaler keys become strings
		}
		if rv.IsNil() {
			return nil
		}
		m := make(map[string]any, rv.Len())
		for k, e := range rv.Seq2() {
			m[k.String()] = e.Interface()
		}
		return m
	case reflect.Slice, reflect.Array:
		if rv.Kind() == reflect.Slice && rv.IsNil() {
			return nil
		}
		if rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Uint8 {
			return string(rv.Bytes()) // named byte slices are text, not number lists
		}
		s := make([]any, 0, rv.Len())
		for _, e := range rv.Seq2() {
			s = append(s, e.Interface())
		}
		return s
	}
	return v
}

// viaJSON converts v to its generic JSON form. Values encoding/json cannot
// marshal (channels, funcs, cyclic data) fall back to their fmt form.
func viaJSON(v any) any {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	out, err := decodeJSON(data)
	if err != nil {
		return fmt.Sprint(v)
	}
	return out
}

// scalar renders a non-container value as a string. JSON null becomes "NULL".
func scalar(v any) string {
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
func (n *Node) Fields() []string { return slices.Sorted(maps.Keys(n.fields)) }

// Arrays returns the names of n's scalar arrays, sorted.
func (n *Node) Arrays() []string { return slices.Sorted(maps.Keys(n.arrays)) }

// Subs returns the names of n's sub-entities, sorted.
func (n *Node) Subs() []string { return slices.Sorted(maps.Keys(n.subs)) }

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
