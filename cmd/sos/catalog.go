package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/system-one-playground/sos"
)

const catalogUsage = `usage:
  sos catalog list [--dir DIR] [--json]
  sos catalog inspect TABLE [--limit N] [--dir DIR] [--json]
  sos catalog drop TABLE [--dir DIR]
`

func cmdCatalog(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, catalogUsage)
		return 2
	}
	sub, rest := args[0], args[1:]
	dir := "."
	asJSON := false
	limit := 10
	var positional []string
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case "--dir":
			if i+1 >= len(rest) {
				fmt.Fprintln(stderr, "missing value for --dir")
				return 2
			}
			dir = rest[i+1]
			i++
		case "--limit":
			if i+1 >= len(rest) {
				fmt.Fprintln(stderr, "missing value for --limit")
				return 2
			}
			n, err := strconv.Atoi(rest[i+1])
			if err != nil || n < 1 {
				fmt.Fprintf(stderr, "invalid --limit %q\n", rest[i+1])
				return 2
			}
			limit = n
			i++
		case "--json":
			asJSON = true
		default:
			positional = append(positional, rest[i])
		}
	}

	switch sub {
	case "list":
		tables, err := sos.ListCatalogTables(dir)
		if err != nil {
			fmt.Fprintf(stderr, "catalog list failed: %v\n", err)
			return 1
		}
		if asJSON {
			b, _ := json.MarshalIndent(tables, "", "  ")
			fmt.Fprintln(stdout, string(b))
			return 0
		}
		if len(tables) == 0 {
			fmt.Fprintln(stdout, "No local catalog tables found.")
			return 0
		}
		for _, t := range tables {
			keyNote := ""
			if t.KeyColumn != "" {
				keyNote = " key=" + t.KeyColumn
			}
			fmt.Fprintf(stdout, "%s  (%d rows%s)  cols=[%s]  updated=%s\n", t.Name, t.RowCount, keyNote, strings.Join(t.Columns, ", "), t.UpdatedAt)
		}
		return 0

	case "inspect":
		if len(positional) == 0 {
			fmt.Fprint(stderr, catalogUsage)
			return 2
		}
		rows, err := sos.LoadCatalogTable(dir, positional[0])
		if err != nil {
			fmt.Fprintf(stderr, "catalog inspect failed: %v\n", err)
			return 1
		}
		shown := rows
		if len(shown) > limit {
			shown = shown[:limit]
		}
		if asJSON {
			b, _ := json.MarshalIndent(shown, "", "  ")
			fmt.Fprintln(stdout, string(b))
			return 0
		}
		fmt.Fprintf(stdout, "Table %s (%d total rows, showing %d):\n", positional[0], len(rows), len(shown))
		for _, row := range shown {
			b, _ := json.Marshal(row)
			fmt.Fprintln(stdout, " ", string(b))
		}
		return 0

	case "drop":
		if len(positional) == 0 {
			fmt.Fprint(stderr, catalogUsage)
			return 2
		}
		if err := sos.DropCatalogTable(dir, positional[0]); err != nil {
			fmt.Fprintf(stderr, "catalog drop failed: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "Dropped catalog table %s.\n", positional[0])
		return 0

	default:
		fmt.Fprint(stderr, catalogUsage)
		return 2
	}
}
