# map2struct

Turn any decoded JSON (or `map[string]interface{}`) into CSV rows without
writing a Go struct for it. You name the columns you want as dotted paths,
and map2struct works out the rows.

```
go get github.com/tbal999/map2struct
```

Requires Go 1.25 or later.

## Quick start

```go
data := []byte(`[
	{"id": "A-1", "customer": {"name": "Ann"},
	 "lines": [{"sku": "mug", "qty": 2}, {"sku": "tea", "qty": 1}]},
	{"id": "A-2", "customer": {"name": "Bob"},
	 "lines": [{"sku": "pot", "qty": 1}]}
]`)

root, err := map2struct.FromJSON(data)
if err != nil {
	log.Fatal(err)
}

fmt.Println(root.Paths()) // which columns are available?

root.WriteCSV(os.Stdout,
	"items.id", "items.customer.name", "items.lines.sku", "items.lines.qty")
```

```
[items.customer.name items.id items.lines.qty items.lines.sku]
items.id,items.customer.name,items.lines.sku,items.lines.qty
A-1,Ann,mug,2
A-1,Ann,tea,1
A-2,Bob,pot,1
```

A top-level JSON array is read as if it were `{"items": [...]}`, so its
elements are reached through `items.`.

## How rows are built

A path such as `items.lines.sku` goes from the node you call it on, through
sub-entities, to a field or an array. Every array of objects or values that a
path passes through is expanded into rows:

- **Columns that share a prefix stay together.** `items.lines.sku` and
  `items.lines.qty` always come from the same line, and that line's order
  supplies `items.id`.
- **Unrelated branches are crossed.** If you ask for `friends.name` and `tags`,
  you get one row per friend per tag. On wide data the row count grows fast.
- **Earlier columns vary slowest.** Rows come out as if they were nested loops
  in column order.
- **Missing data gives blanks, not lost rows.** A missing field, a missing
  object or an empty array leaves blank cells, like a left join.

To get rows without CSV, use `Rows(paths...)`, which returns an `iter.Seq[[]string]`
you can stream with `for row := range rows`, or `Table(paths...)`, which
collects them into a `[][]string`. `WriteCSV` streams too, so a large cross
product is never held in memory all at once.

## Walking the tree yourself

Each JSON object becomes a `*Node`. Its keys are sorted into three groups:

| JSON value                         | stored as  | read with                |
|------------------------------------|------------|--------------------------|
| string, number, bool, null         | field      | `Field`, `LookupField`   |
| array of scalars                   | array      | `Array`                  |
| object, or each object in an array | sub-entity | `Get` → `[]*Node`        |

```go
root := map2struct.New(m) // or FromJSON(data)

root.Field("name")          // "Susie Noble"   ("" if missing)
root.Array("tags")          // []string{...}   (nil if missing)
for _, f := range root.Get("friends") {
	fmt.Println(f.Index, f.Field("name"))
}

root.Fields(); root.Arrays(); root.Subs() // sorted key names
root.Print()                              // summary of this node's keys
```

Every value is stored as a string. Numbers keep their exact JSON text when
you use `FromJSON`, so large IDs don't lose precision. `null` becomes `"NULL"`.
Arrays nested inside arrays are flattened. If an array mixes objects and plain
values, the objects become sub-entities and the plain values become the array.

## From any Go value

`FromAny` accepts whatever data you already have:

```go
root, err := map2struct.FromAny(orders) // []Order, *Order, map[string]any, []byte JSON...
root.WriteCSV(os.Stdout, "items.id", "items.lines.sku")
```

- A map or struct becomes the top node.
- A slice or array becomes `items`, the same as a top-level JSON array.
- `[]byte` and `json.RawMessage` are decoded as JSON.

Structs anywhere in the value are converted through `encoding/json`, so the
paths you use are your json tag names. `omitempty`, `json:"-"` and custom
marshalers such as `time.Time` behave as they do in your JSON output. A lone
string or number, or a nil value, is an error.

`New` takes a `map[string]any` directly and applies the same conversions to
the values inside it.

## Limitations

- Keys that contain `.` can't be addressed by a path.
- A path that ends at a sub-entity, such as `friends` instead of
  `friends.name`, gives blank cells.
