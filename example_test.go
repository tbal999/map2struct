package map2struct_test

import (
	"fmt"
	"log"
	"os"

	"github.com/tbal999/map2struct"
)

func Example() {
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

	// What columns are there?
	fmt.Println(root.Paths())

	// One row per order line, with its order's fields alongside.
	err = root.WriteCSV(os.Stdout,
		"items.id", "items.customer.name", "items.lines.sku", "items.lines.qty")
	if err != nil {
		log.Fatal(err)
	}
	// Output:
	// [items.customer.name items.id items.lines.qty items.lines.sku]
	// items.id,items.customer.name,items.lines.sku,items.lines.qty
	// A-1,Ann,mug,2
	// A-1,Ann,tea,1
	// A-2,Bob,pot,1
}
