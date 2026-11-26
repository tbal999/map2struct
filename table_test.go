package map2struct

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
)

func TestTableCorrelatesAndCrosses(t *testing.T) {
	root := mustJSON(t, personJSON)

	rows, err := root.Table("name", "friends.id", "friends.name", "tags")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 9 {
		t.Fatalf("got %d rows, want 3 friends x 3 tags = 9", len(rows))
	}
	assertEqual(t, rows[:4], [][]string{
		{"Susie Noble", "0", "Diane Martinez", "consequat"},
		{"Susie Noble", "0", "Diane Martinez", "magna"},
		{"Susie Noble", "0", "Diane Martinez", "exercitation"},
		{"Susie Noble", "1", "Keller Schneider", "consequat"},
	})

	// Column order decides loop order: tags first means tags vary slowest.
	rows, _ = root.Table("tags", "friends.name")
	assertEqual(t, rows[:2], [][]string{
		{"consequat", "Diane Martinez"},
		{"consequat", "Keller Schneider"},
	})
}

func TestTableDeepNesting(t *testing.T) {
	root := mustJSON(t, `[
		{"id": "A", "customer": {"name": "Ann"}, "lines": [{"sku": "x", "qty": 1}, {"sku": "y", "qty": 2}]},
		{"id": "B", "customer": {"name": "Bob"}, "lines": [{"sku": "z", "qty": 5}]}
	]`)

	rows, err := root.Table("items.id", "items.customer.name", "items.lines.sku", "items.lines.qty")
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, rows, [][]string{
		{"A", "Ann", "x", "1"},
		{"A", "Ann", "y", "2"},
		{"B", "Bob", "z", "5"},
	})

	// Starting from a sub-entity works the same way.
	rows, _ = root.Get("items")[1].Table("id", "lines.sku")
	assertEqual(t, rows, [][]string{{"B", "z"}})
}

func TestTableKeepsRowsWithMissingData(t *testing.T) {
	root := mustJSON(t, `{"orders": [
		{"id": 1, "lines": [{"sku": "x"}], "tags": ["gift"]},
		{"id": 2, "lines": [], "tags": []},
		{"id": 3}
	]}`)

	rows, err := root.Table("orders.id", "orders.lines.sku", "orders.tags", "orders.note")
	if err != nil {
		t.Fatal(err)
	}
	assertEqual(t, rows, [][]string{
		{"1", "x", "gift", ""},
		{"2", "", "", ""},
		{"3", "", "", ""},
	})
}

func TestTableEdgeCases(t *testing.T) {
	root := mustJSON(t, `{"a": "leaf", "tags": ["t1", "t2"], "kids": [{"a": "k1"}, {"a": "k2"}]}`)

	t.Run("repeated path reads the same value", func(t *testing.T) {
		rows, _ := root.Table("tags", "tags")
		assertEqual(t, rows, [][]string{{"t1", "t1"}, {"t2", "t2"}})
	})

	t.Run("path naming a sub-entity is blank", func(t *testing.T) {
		rows, _ := root.Table("a", "kids")
		assertEqual(t, rows, [][]string{{"leaf", ""}})
	})

	t.Run("invalid paths", func(t *testing.T) {
		for _, paths := range [][]string{{}, {""}, {"a..b"}, {".a"}, {"a."}} {
			if _, err := root.Table(paths...); err == nil {
				t.Errorf("Table(%q): expected error", paths)
			}
		}
	})
}

func TestWriteCSV(t *testing.T) {
	root := mustJSON(t, personJSON)

	var b strings.Builder
	if err := root.WriteCSV(&b, "name", "balance", "friends.name"); err != nil {
		t.Fatal(err)
	}
	assertEqual(t, b.String(), `name,balance,friends.name
Susie Noble,"$1,241.70",Diane Martinez
Susie Noble,"$1,241.70",Keller Schneider
Susie Noble,"$1,241.70",Imogene Kemp
`)

	if err := root.WriteCSV(&b, "bad..path"); err == nil {
		t.Error("expected error for invalid path")
	}
}

func TestPaths(t *testing.T) {
	root := mustJSON(t, `{"id": 1, "tags": [], "kids": [{"a": 1}, {"b": 2, "deep": {"c": 3}}]}`)
	assertEqual(t, root.Paths(), []string{"id", "kids.a", "kids.b", "kids.deep.c", "tags"})
}

func TestRowsStreamsAndStopsEarly(t *testing.T) {
	root := mustJSON(t, personJSON)

	rows, err := root.Rows("friends.name", "tags")
	if err != nil {
		t.Fatal(err)
	}

	var got [][]string
	for row := range rows {
		got = append(got, row)
		if len(got) == 2 {
			break
		}
	}
	assertEqual(t, got, [][]string{
		{"Diane Martinez", "consequat"},
		{"Diane Martinez", "magna"},
	})

	// Yielded rows are independent copies, and the sequence can be re-run.
	got[0][0] = "changed"
	first := slices.Collect(rows)[0]
	assertEqual(t, first, []string{"Diane Martinez", "consequat"})
}

func TestRowsBlanksMissingBranchAfterFilledOne(t *testing.T) {
	// The second order has no customer; its cells must not inherit Ann.
	root := mustJSON(t, `[{"id": 1, "customer": {"name": "Ann"}}, {"id": 2}]`)
	rows, _ := root.Table("items.id", "items.customer.name")
	assertEqual(t, rows, [][]string{{"1", "Ann"}, {"2", ""}})
}

func BenchmarkWriteCSV(b *testing.B) {
	orders := make([]any, 1000)
	for i := range orders {
		lines := make([]any, 10)
		for j := range lines {
			lines[j] = map[string]any{"sku": fmt.Sprintf("sku-%d", j), "qty": j}
		}
		orders[i] = map[string]any{"id": i, "customer": map[string]any{"name": "x"}, "lines": lines}
	}
	root := New(map[string]any{"orders": orders})

	for b.Loop() {
		if err := root.WriteCSV(io.Discard,
			"orders.id", "orders.customer.name", "orders.lines.sku", "orders.lines.qty"); err != nil {
			b.Fatal(err)
		}
	}
}
