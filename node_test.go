package map2struct

import (
	"encoding/json"
	"fmt"
	"net"
	"reflect"
	"testing"
	"time"
)

const personJSON = `{
	"_id": "617c120ab7a3fa5dd968346d",
	"index": 0,
	"isActive": true,
	"balance": "$1,241.70",
	"age": 37,
	"name": "Susie Noble",
	"latitude": -39.228822,
	"spouse": null,
	"address": {"street": "266 Legion Street", "city": "Cressey"},
	"tags": ["consequat", "magna", "exercitation"],
	"friends": [
		{"id": 0, "name": "Diane Martinez"},
		{"id": 1, "name": "Keller Schneider"},
		{"id": 2, "name": "Imogene Kemp"}
	]
}`

func mustJSON(t *testing.T, s string) *Node {
	t.Helper()
	n, err := FromJSON([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func assertEqual(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %#v\nwant %#v", got, want)
	}
}

func TestIngestFixture(t *testing.T) {
	root := mustJSON(t, personJSON)

	assertEqual(t, root.Name, "root")
	assertEqual(t, root.Root, (*Node)(nil))
	assertEqual(t, root.Fields(), []string{"_id", "age", "balance", "index", "isActive", "latitude", "name", "spouse"})
	assertEqual(t, root.Arrays(), []string{"tags"})
	assertEqual(t, root.Subs(), []string{"address", "friends"})

	assertEqual(t, root.Field("age"), "37")
	assertEqual(t, root.Field("isActive"), "true")
	assertEqual(t, root.Field("latitude"), "-39.228822")
	assertEqual(t, root.Field("spouse"), "NULL")
	assertEqual(t, root.Array("tags"), []string{"consequat", "magna", "exercitation"})

	addr := root.Get("address")
	if len(addr) != 1 {
		t.Fatalf("address: got %d nodes, want 1", len(addr))
	}
	assertEqual(t, addr[0].Field("city"), "Cressey")

	friends := root.Get("friends")
	if len(friends) != 3 {
		t.Fatalf("friends: got %d nodes, want 3", len(friends))
	}
	for i, f := range friends {
		assertEqual(t, f.Name, "friends")
		assertEqual(t, f.Index, i)
		assertEqual(t, f.Root, root)
	}
	assertEqual(t, friends[2].Field("name"), "Imogene Kemp")
}

// The original hand-rolled loop style still works.
func TestManualLoops(t *testing.T) {
	m := map[string]any{}
	if err := json.Unmarshal([]byte(personJSON), &m); err != nil {
		t.Fatal(err)
	}
	root := New(m)

	var got []string
	for _, tag := range root.Array("tags")[:2] {
		for _, f := range root.Get("friends")[:2] {
			got = append(got, fmt.Sprintf("%s,%s,%s,%s",
				root.Field("name"), f.Field("id"), f.Field("name"), tag))
		}
	}
	assertEqual(t, got, []string{
		"Susie Noble,0,Diane Martinez,consequat",
		"Susie Noble,1,Keller Schneider,consequat",
		"Susie Noble,0,Diane Martinez,magna",
		"Susie Noble,1,Keller Schneider,magna",
	})
}

func TestMissingKeys(t *testing.T) {
	root := mustJSON(t, personJSON)

	assertEqual(t, root.Field("nope"), "")
	_, ok := root.LookupField("nope")
	assertEqual(t, ok, false)
	v, ok := root.LookupField("name")
	assertEqual(t, v, "Susie Noble")
	assertEqual(t, ok, true)
	assertEqual(t, root.Get("nope"), []*Node(nil))
	assertEqual(t, root.Array("nope"), []string(nil))
}

func TestArrayShapes(t *testing.T) {
	root := mustJSON(t, `{
		"nested":    [[1, 2], [3, [4]]],
		"nestedObj": [[{"a": 1}], [{"a": 2}]],
		"mixed":     [1, {"a": "x"}, "s", null, false],
		"objs":      [{"a": 1}],
		"empty":     []
	}`)

	assertEqual(t, root.Array("nested"), []string{"1", "2", "3", "4"})

	nestedObj := root.Get("nestedObj")
	assertEqual(t, len(nestedObj), 2)
	assertEqual(t, nestedObj[1].Field("a"), "2")
	assertEqual(t, nestedObj[1].Index, 1)

	assertEqual(t, root.Array("mixed"), []string{"1", "s", "NULL", "false"})
	assertEqual(t, len(root.Get("mixed")), 1)

	// Arrays of only objects are sub-entities, not arrays; [] stays an array.
	assertEqual(t, root.Arrays(), []string{"empty", "mixed", "nested"})
	assertEqual(t, root.Array("empty"), []string{})
}

func TestHandBuiltTypes(t *testing.T) {
	s := "pointed"
	root := New(map[string]any{
		"int":    42,
		"int64":  int64(9007199254740993),
		"f32":    float32(1.5),
		"ptr":    &s,
		"nilPtr": (*string)(nil),
		"bytes":  []byte("raw"),
		"ints":   []int{1, 2},
		"objs":   []map[string]any{{"a": 1}, {"a": 2}},
		"typed":  map[string]string{"k": "v"},
		"struct": struct{ A int }{7},
	})

	assertEqual(t, root.Field("int"), "42")
	assertEqual(t, root.Field("int64"), "9007199254740993")
	assertEqual(t, root.Field("f32"), "1.5")
	assertEqual(t, root.Field("ptr"), "pointed")
	assertEqual(t, root.Field("nilPtr"), "NULL")
	assertEqual(t, root.Field("bytes"), "raw")
	assertEqual(t, root.Array("ints"), []string{"1", "2"})
	assertEqual(t, len(root.Get("objs")), 2)
	assertEqual(t, root.Get("typed")[0].Field("k"), "v")
	assertEqual(t, root.Get("struct")[0].Field("A"), "7")
}

func TestFromJSON(t *testing.T) {
	t.Run("exact numbers", func(t *testing.T) {
		root := mustJSON(t, `{"id": 12345678901234567890, "f": 1.10}`)
		assertEqual(t, root.Field("id"), "12345678901234567890")
		assertEqual(t, root.Field("f"), "1.10")
	})

	t.Run("top-level array", func(t *testing.T) {
		root := mustJSON(t, `[{"id": 1}, {"id": 2}]`)
		items := root.Get(RootArrayKey)
		assertEqual(t, len(items), 2)
		assertEqual(t, items[1].Field("id"), "2")
	})

	for name, in := range map[string]string{
		"scalar":   `42`,
		"invalid":  `{"a":`,
		"trailing": `{"a":1} {"b":2}`,
		"empty":    ``,
	} {
		t.Run("rejects "+name, func(t *testing.T) {
			if _, err := FromJSON([]byte(in)); err == nil {
				t.Errorf("FromJSON(%q): expected error", in)
			}
		})
	}
}

func TestString(t *testing.T) {
	root := mustJSON(t, `{"b": 1, "a": "x", "tags": ["t"], "kids": [{"n": 1}, {"n": 2}]}`)
	assertEqual(t, root.String(),
		"name: root\nfields: [a b]\narrays: [tags]\nsubs: [kids(2)]\n")
	assertEqual(t, root.Get("kids")[0].String(),
		"name: kids\nparent: root\nfields: [n]\narrays: []\nsubs: []\n")
}

type line struct {
	SKU      string `json:"sku"`
	Qty      int    `json:"qty"`
	Note     string `json:"note,omitempty"`
	internal string
}

type order struct {
	ID      uint64            `json:"id"`
	Placed  time.Time         `json:"placed"`
	Lines   []line            `json:"lines"`
	Meta    map[int]string    `json:"meta"`
	Raw     json.RawMessage   `json:"raw"`
	From    net.IP            `json:"from"`
	Labels  map[string]string `json:"labels"`
	Cancel  *time.Time        `json:"cancelled"`
	Ignored string            `json:"-"`
}

func TestFromAny(t *testing.T) {
	placed := time.Date(2026, 11, 26, 9, 30, 0, 0, time.UTC)
	o := order{
		ID:      18446744073709551615,
		Placed:  placed,
		Lines:   []line{{SKU: "mug", Qty: 2, internal: "x"}, {SKU: "tea", Qty: 1, Note: "loose"}},
		Meta:    map[int]string{7: "seven"},
		Raw:     json.RawMessage(`{"nested": [1, 2]}`),
		From:    net.ParseIP("10.0.0.1"),
		Labels:  map[string]string{"channel": "web"},
		Ignored: "secret",
	}

	t.Run("struct uses json tags and marshalers", func(t *testing.T) {
		root, err := FromAny(o)
		if err != nil {
			t.Fatal(err)
		}
		assertEqual(t, root.Field("id"), "18446744073709551615")
		assertEqual(t, root.Field("placed"), "2026-11-26T09:30:00Z")
		assertEqual(t, root.Field("from"), "10.0.0.1")
		assertEqual(t, root.Field("cancelled"), "NULL")
		_, ok := root.LookupField("Ignored")
		assertEqual(t, ok, false)
		assertEqual(t, root.Get("meta")[0].Field("7"), "seven")
		assertEqual(t, root.Get("raw")[0].Array("nested"), []string{"1", "2"})
		assertEqual(t, root.Get("labels")[0].Field("channel"), "web")
		assertEqual(t, root.Get("lines")[0].Fields(), []string{"qty", "sku"}) // omitempty, unexported dropped

		rows, _ := root.Table("id", "lines.sku", "lines.note")
		assertEqual(t, rows, [][]string{
			{"18446744073709551615", "mug", ""},
			{"18446744073709551615", "tea", "loose"},
		})
	})

	t.Run("pointer and slice of structs", func(t *testing.T) {
		root, err := FromAny(&[]order{o, o})
		if err != nil {
			t.Fatal(err)
		}
		assertEqual(t, len(root.Get(RootArrayKey)), 2)
		assertEqual(t, root.Get(RootArrayKey)[1].Field("placed"), "2026-11-26T09:30:00Z")
	})

	t.Run("structs nested in hand-built maps", func(t *testing.T) {
		root, err := FromAny(map[string]any{"order": o, "when": placed})
		if err != nil {
			t.Fatal(err)
		}
		assertEqual(t, root.Field("when"), "2026-11-26T09:30:00Z")
		assertEqual(t, root.Get("order")[0].Field("from"), "10.0.0.1")
	})

	t.Run("bytes are JSON", func(t *testing.T) {
		for _, in := range []any{[]byte(`{"a": 1}`), json.RawMessage(`{"a": 1}`)} {
			root, err := FromAny(in)
			if err != nil {
				t.Fatal(err)
			}
			assertEqual(t, root.Field("a"), "1")
		}
	})

	t.Run("named byte slice is text", func(t *testing.T) {
		type blob []byte
		root, _ := FromAny(map[string]any{"b": blob("hi")})
		assertEqual(t, root.Field("b"), "hi")
	})

	t.Run("unmarshalable values fall back to fmt", func(t *testing.T) {
		root, _ := FromAny(map[string]any{"ch": struct{ C chan int }{}})
		assertEqual(t, root.Field("ch"), "{<nil>}")
	})

	for name, in := range map[string]any{
		"nil":     nil,
		"string":  "hello",
		"number":  42,
		"nil map": map[string]any(nil),
		"nil ptr": (*order)(nil),
		"time":    placed,
	} {
		t.Run("rejects "+name, func(t *testing.T) {
			if _, err := FromAny(in); err == nil {
				t.Errorf("FromAny(%#v): expected error", in)
			}
		})
	}
}
