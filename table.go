package map2struct

import (
	"encoding/csv"
	"fmt"
	"io"
	"strings"
)

// Table flattens the tree under n into rows, with one column per path.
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
// gives blank cells. Keys containing "." cannot be addressed.
func (n *Node) Table(paths ...string) ([][]string, error) {
	p, err := buildPlan(paths)
	if err != nil {
		return nil, err
	}

	frags := p.expand(n)
	rows := make([][]string, len(frags))
	for i, f := range frags {
		row := make([]string, len(paths))
		for col, v := range f {
			row[col] = v
		}
		rows[i] = row
	}
	return rows, nil
}

// WriteCSV writes a header row of paths, then n.Table(paths...), as CSV.
func (n *Node) WriteCSV(w io.Writer, paths ...string) error {
	rows, err := n.Table(paths...)
	if err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	if err := cw.Write(paths); err != nil {
		return err
	}
	return cw.WriteAll(rows)
}

// Paths lists every field and array path reachable from n, in the form
// Table accepts, sorted. Sub-entities sharing a name are merged, so a key
// present on only some of them is still listed.
func (n *Node) Paths() []string {
	seen := map[string]bool{}
	n.collectPaths("", seen)
	return sortedKeys(seen)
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
		for _, s := range segs {
			if s == "" {
				return nil, fmt.Errorf("map2struct: invalid path %q", path)
			}
		}
		cur := root
		for _, s := range segs[:len(segs)-1] {
			cur = cur.item(s, "sub").child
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

// frag is part of a row: column index -> value.
type frag map[int]string

func (p *plan) expand(n *Node) []frag {
	sets := make([][]frag, 0, len(p.items))
	for _, it := range p.items {
		var set []frag
		if it.child != nil {
			for _, sub := range n.subs[it.name] {
				set = append(set, it.child.expand(sub)...)
			}
		} else {
			for _, v := range n.leafValues(it.name) {
				f := make(frag, len(it.cols))
				for _, c := range it.cols {
					f[c] = v
				}
				set = append(set, f)
			}
		}
		if len(set) == 0 {
			set = []frag{{}}
		}
		sets = append(sets, set)
	}
	return product(sets)
}

func (n *Node) leafValues(name string) []string {
	if v, ok := n.fields[name]; ok {
		return []string{v}
	}
	return n.arrays[name]
}

// product combines one frag from each set in every way, earliest set
// varying slowest.
func product(sets [][]frag) []frag {
	acc := []frag{{}}
	for _, set := range sets {
		next := make([]frag, 0, len(acc)*len(set))
		for _, a := range acc {
			for _, b := range set {
				f := make(frag, len(a)+len(b))
				for k, v := range a {
					f[k] = v
				}
				for k, v := range b {
					f[k] = v
				}
				next = append(next, f)
			}
		}
		acc = next
	}
	return acc
}
