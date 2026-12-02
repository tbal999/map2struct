package map2struct

import (
	"encoding/csv"
	"fmt"
	"io"
	"iter"
	"maps"
	"slices"
	"strings"
)

// Rows flattens the tree under n into rows, with one column per path,
// yielding them one at a time so large results can be streamed rather than
// held in memory. Each yielded row is a fresh slice the caller may keep.
//
// A path is a dot-separated route from n to a field or array, such as "name",
// "friends.name" or "orders.lines.sku". Every sub-entity and array a path
// passes through is expanded into rows:
//
//   - Columns that share a prefix stay on the same entity, so "friends.id"
//     and "friends.name" always come from the same friend.
//   - Unrelated branches are crossed: "friends.name" with "tags" gives one
//     row per friend per tag. Mind the row count on wide data.
//   - Rows are ordered as nested loops in column order: the branch named
//     first varies slowest.
//   - A missing field, a missing branch or an empty array gives blank cells
//     rather than dropping the row, like a left join.
//
// A path whose last part names a sub-entity rather than a field or array
// gives blank cells. Keys containing "." cannot be addressed. The only error
// is a malformed path list; missing data never errors.
func (n *Node) Rows(paths ...string) (iter.Seq[[]string], error) {
	p, err := buildPlan(paths)
	if err != nil {
		return nil, err
	}
	return func(yield func([]string) bool) {
		row := make([]string, len(paths))
		p.walk(n, row, 0, func() bool { return yield(slices.Clone(row)) })
	}, nil
}

// Table is Rows collected into a slice.
func (n *Node) Table(paths ...string) ([][]string, error) {
	rows, err := n.Rows(paths...)
	if err != nil {
		return nil, err
	}
	return slices.Collect(rows), nil
}

// WriteCSV writes a header row of paths, then n.Rows(paths...), as CSV.
func (n *Node) WriteCSV(w io.Writer, paths ...string) error {
	rows, err := n.Rows(paths...)
	if err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	if err := cw.Write(paths); err != nil {
		return err
	}
	for row := range rows {
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// Paths lists every field and array path reachable from n, in the form
// Rows accepts, sorted. Sub-entities sharing a name are merged, so a key
// present on only some of them is still listed.
func (n *Node) Paths() []string {
	seen := map[string]bool{}
	n.collectPaths("", seen)
	return slices.Sorted(maps.Keys(seen))
}

func (n *Node) collectPaths(prefix string, seen map[string]bool) {
	for k := range n.fields {
		seen[prefix+k] = true
	}
	for k := range n.arrays {
		seen[prefix+k] = true
	}
	for k, subs := range n.subs {
		for _, s := range subs {
			s.collectPaths(prefix+k+".", seen)
		}
	}
}

// plan is the column paths arranged as a tree that mirrors the data.
// items keeps first-appearance order so row ordering follows column order.
type plan struct {
	items  []*planItem
	byName map[string]*planItem
	cols   []int // every column at or below this level, for blanking
}

type planItem struct {
	name  string
	cols  []int // non-nil: a field/array read into these columns
	child *plan // non-nil: a sub-entity to descend into
}

func buildPlan(paths []string) (*plan, error) {
	if len(paths) == 0 {
		return nil, fmt.Errorf("map2struct: no columns given")
	}
	root := newPlan()
	for col, path := range paths {
		segs := strings.Split(path, ".")
		if slices.Contains(segs, "") {
			return nil, fmt.Errorf("map2struct: invalid path %q", path)
		}
		cur := root
		for _, s := range segs[:len(segs)-1] {
			cur = cur.item(s, "sub").child
			cur.cols = append(cur.cols, col)
		}
		leaf := cur.item(segs[len(segs)-1], "leaf")
		leaf.cols = append(leaf.cols, col)
	}
	return root, nil
}

func newPlan() *plan {
	return &plan{byName: map[string]*planItem{}}
}

// item returns the item for name, creating it if needed. A name used as both
// a leaf and a sub-entity ("a" and "a.b") gets separate items.
func (p *plan) item(name, kind string) *planItem {
	key := kind + ":" + name
	if it, ok := p.byName[key]; ok {
		return it
	}
	it := &planItem{name: name}
	if kind == "sub" {
		it.child = newPlan()
	}
	p.items = append(p.items, it)
	p.byName[key] = it
	return it
}

var blank = []string{""}

// walk fills row with each combination of values for p.items[i:] on n, in
// order, calling next once per complete combination. It returns false as
// soon as next does, so a consumer can stop early.
func (p *plan) walk(n *Node, row []string, i int, next func() bool) bool {
	if i == len(p.items) {
		return next()
	}
	it := p.items[i]
	rest := func() bool { return p.walk(n, row, i+1, next) }

	if it.child == nil {
		values := n.leafValues(it.name)
		if len(values) == 0 {
			values = blank
		}
		for _, v := range values {
			for _, c := range it.cols {
				row[c] = v
			}
			if !rest() {
				return false
			}
		}
		return true
	}

	subs := n.subs[it.name]
	if len(subs) == 0 {
		for _, c := range it.child.cols {
			row[c] = ""
		}
		return rest()
	}
	for _, sub := range subs {
		if !it.child.walk(sub, row, 0, rest) {
			return false
		}
	}
	return true
}

func (n *Node) leafValues(name string) []string {
	if v, ok := n.fields[name]; ok {
		return []string{v}
	}
	return n.arrays[name]
}
