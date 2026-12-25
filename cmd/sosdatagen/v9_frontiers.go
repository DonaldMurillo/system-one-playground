package main

import (
	"fmt"
	"math/rand"
	"strings"
)

// genV9Frontiers generates diverse, sos.Check-verified v9 training examples
// covering Waves 7-14 frontiers:
//   - Dirty office date normalization (`iso_date of`) & multi-sheet Excel workbooks
//   - Word `.docx` table reading (`read ... as docx_table`)
//   - Multi-page PDF table extraction (`read ... as pdf_table`)
//   - PowerPoint `.pptx` slide deck export (`save ... as pptx`)
//   - KV-deduplicated local folder watchers (`watch folder ... tracking ... called file:`)
//   - Recurring schedules (`stream scheduled times` / `stream a tick now and every ...`)
//   - Data validation contracts (`validate ... called ... rejects ...:`)
//   - Reusable plain-English recipes (`to <name> with file_path:`)
func genV9Frontiers(rng *rand.Rand) rawExample {
	switch rng.Intn(10) {
	case 0: // DOCX table -> filter -> PPTX executive deck
		src := pick(rng, []string{"q4_vendors.docx", "quarterly_spend.docx", "vendor_table.docx", "audit_report.docx"})
		out := pick(rng, []string{"board_deck.pptx", "exec_slides.pptx", "q4_slides.pptx", "summary_deck.pptx"})
		field := pick(rng, []string{"amount", "total", "cost", "spend"})
		thresh := pick(rng, []int{250, 500, 1000, 2500})
		tmpl := pick(rng, []string{
			"Read tables from %s, keep rows where %s > %d, and export to %s.",
			"Extract the table in %s, filter for %s greater than %d, and create a PowerPoint deck called %s.",
			"Open %s as a Word table, keep entries with %s > %d, and save as slides in %s.",
		})
		return rawExample{
			tier: "v9_doc_intel", category: "v9_docx_table_pptx",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), field, thresh, quoteOrBareFile(rng, out)),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as docx_table called rows",
				fmt.Sprintf("keep rows where %s > $NUM0", field),
				"save rows as pptx in $STR1",
			},
		}

	case 1: // Multi-page PDF table -> filter + sort -> CSV/XLSX/PPTX
		src := pick(rng, []string{"invoices_multipage.pdf", "statement.pdf", "ledger_pages.pdf", "ap_report.pdf"})
		outFmt := pick(rng, []string{"csv", "xlsx", "pptx"})
		out := fmt.Sprintf("%s.%s", pick(rng, []string{"clean_invoices", "paid_summary", "pdf_export", "ledger_out"}), outFmt)
		statusVal := pick(rng, []string{"Paid", "Open", "Approved", "Posted"})
		sortField := pick(rng, []string{"amount", "total", "balance"})
		tmpl := pick(rng, []string{
			"Extract tables from %s, keep rows where status is %q, sort by %s descending, and save to %s.",
			"Read %s as a PDF table, filter status equals %q, order by %s highest first, and export to %s.",
		})
		return rawExample{
			tier: "v9_doc_intel", category: "v9_pdf_table_export",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), statusVal, sortField, quoteOrBareFile(rng, out)),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as pdf_table called pdf_rows",
				"keep pdf_rows where status == $STR1",
				fmt.Sprintf("sort pdf_rows by %s descending", sortField),
				fmt.Sprintf("save pdf_rows as %s in $STR2", outFmt),
			},
		}

	case 2: // Date standardization with `iso_date of`
		src := pick(rng, []string{"travel_claims.xlsx", "expenses.csv", "orders.csv", "invoices.xlsx"})
		srcFmt := "csv"
		if strings.HasSuffix(src, ".xlsx") {
			srcFmt = "xlsx"
		}
		out := pick(rng, []string{"normalized.csv", "clean_dates.xlsx", "standardized.json"})
		outFmt := "csv"
		if strings.HasSuffix(out, ".xlsx") {
			outFmt = "xlsx"
		} else if strings.HasSuffix(out, ".json") {
			outFmt = "json"
		}
		dateCol := pick(rng, []string{"claim_date", "due_date", "order_date", "invoice_date"})
		tmpl := pick(rng, []string{
			"Read %s, standardize %s to YYYY-MM-DD dates, sort by %s ascending, and save to %s.",
			"Open %s, normalize the %s column to ISO dates, sort chronologically by %s, and export to %s.",
		})
		return rawExample{
			tier: "v9_dirty_office", category: "v9_iso_date_normalize",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), dateCol, dateCol, quoteOrBareFile(rng, out)),
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("read $STR0 as %s called records", srcFmt),
				"for each row in records:",
				fmt.Sprintf("  set %s of row to iso_date of %s of row", dateCol, dateCol),
				fmt.Sprintf("sort records by %s ascending", dateCol),
				fmt.Sprintf("save records as %s in $STR1", outFmt),
			},
		}

	case 3: // Multi-sheet Excel workbook (split by group into tabs)
		src := pick(rng, []string{"expenses.csv", "sales.csv", "commissions.csv", "ledger.xlsx"})
		srcFmt := "csv"
		if strings.HasSuffix(src, ".xlsx") {
			srcFmt = "xlsx"
		}
		grpCol := pick(rng, []string{"department", "region", "category", "team"})
		out := pick(rng, []string{"by_group.xlsx", "workbook.xlsx", "tabs_report.xlsx", "regional.xlsx"})
		tmpl := pick(rng, []string{
			"Split %s by %s into separate sheets in %s.",
			"Read %s, group by %s, and save each %s to its own tab in %s.",
			"Open %s and export each %s into a separate Excel worksheet in %s.",
		})
		var eng string
		if strings.Count(tmpl, "%s") == 4 {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), grpCol, grpCol, quoteOrBareFile(rng, out))
		} else {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), grpCol, quoteOrBareFile(rng, out))
		}
		return rawExample{
			tier: "v9_dirty_office", category: "v9_multisheet_xlsx",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("read $STR0 as %s called records", srcFmt),
				fmt.Sprintf("group records by %s called records_by_%s", grpCol, grpCol),
				fmt.Sprintf("save sheets records_by_%s as xlsx in $STR1", grpCol),
			},
		}

	case 4: // KV-deduplicated folder watcher
		folder := pick(rng, []string{"inbox", "incoming", "dropzone", "uploads"})
		outFmt := pick(rng, []string{"xlsx", "json", "csv", "pptx"})
		outPath := fmt.Sprintf("processed/{file.stem}.%s", outFmt)
		field := pick(rng, []string{"amount", "total", "price"})
		thresh := pick(rng, []int{100, 250, 500, 1000})
		tmpl := pick(rng, []string{
			"Whenever a new csv lands in %s, keep rows where %s > %d and save to %s.",
			"Watch %s for new csv files, filter where %s > %d, and export each to %s.",
		})
		return rawExample{
			tier: "v9_watch_schedule", category: "v9_watch_folder_kv",
			english: fmt.Sprintf(tmpl, quoteLit(rng, folder), field, thresh, quoteLit(rng, outPath)),
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf(`watch folder $STR0 matching "*.csv" tracking "%s/.sos_watched.json" called file:`, folder),
				"  read file.path as csv called rows",
				fmt.Sprintf("  keep rows where %s > $NUM0", field),
				fmt.Sprintf("  save rows as %s in $STR1", outFmt),
			},
		}

	case 5: // Recurring weekday schedule
		day := pick(rng, []string{"weekday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday"})
		hour := pick(rng, []string{"08:00", "09:00", "09:30", "17:00"})
		src := pick(rng, []string{"sales.csv", "orders.csv", "expenses.csv", "metrics.csv"})
		out := pick(rng, []string{"daily_report.xlsx", "scheduled_summary.pptx", "snapshot.json"})
		outFmt := "xlsx"
		if strings.HasSuffix(out, ".pptx") {
			outFmt = "pptx"
		} else if strings.HasSuffix(out, ".json") {
			outFmt = "json"
		}
		tmpl := pick(rng, []string{
			"Every %s at %s, read %s and save to %s.",
			"Run every %s at %s to load %s and export to %s.",
		})
		return rawExample{
			tier: "v9_watch_schedule", category: "v9_schedule_weekday",
			english: fmt.Sprintf(tmpl, day, hour, quoteOrBareFile(rng, src), quoteOrBareFile(rng, out)),
			kind:    "lower",
			maskedSOS: []string{
				"stream scheduled times",
				fmt.Sprintf("  every %s at %s", day, hour),
				`  in time zone "UTC"`,
				"  called schedule_ticks",
				"for each tick from schedule_ticks:",
				"  read $STR0 as csv called rows",
				fmt.Sprintf("  save rows as %s in $STR1", outFmt),
			},
		}

	case 6: // Interval schedule (`stream a tick now and every N minutes`)
		mins := pick(rng, []int{5, 10, 15, 30})
		src := pick(rng, []string{"metrics.csv", "alerts.csv", "queue.csv"})
		out := pick(rng, []string{"latest.json", "status.csv", "alerts_deck.pptx"})
		outFmt := "json"
		if strings.HasSuffix(out, ".csv") {
			outFmt = "csv"
		} else if strings.HasSuffix(out, ".pptx") {
			outFmt = "pptx"
		}
		tmpl := pick(rng, []string{
			"Every %d minutes, read %s and save to %s.",
			"Poll every %d minutes loading %s and writing %s.",
		})
		return rawExample{
			tier: "v9_watch_schedule", category: "v9_schedule_interval",
			english: fmt.Sprintf(tmpl, mins, quoteOrBareFile(rng, src), quoteOrBareFile(rng, out)),
			kind:    "lower",
			maskedSOS: []string{
				"stream a tick now and every $NUM0 minutes called schedule_ticks",
				"  skipping missed ticks",
				"for each tick from schedule_ticks:",
				"  read $STR0 as csv called rows",
				fmt.Sprintf("  save rows as %s in $STR1", outFmt),
			},
		}

	case 7: // Data validation contract -> clean rows + rejects.csv
		src := pick(rng, []string{"customers.csv", "orders.csv", "leads.csv", "contacts.csv"})
		rej := pick(rng, []string{"rejects.csv", "bad_rows.csv", "invalid.csv"})
		clean := pick(rng, []string{"clean_rows.xlsx", "valid_data.csv", "verified.json"})
		cleanFmt := "xlsx"
		if strings.HasSuffix(clean, ".csv") {
			cleanFmt = "csv"
		} else if strings.HasSuffix(clean, ".json") {
			cleanFmt = "json"
		}
		tmpl := pick(rng, []string{
			"Validate %s: id must be required and unique, email must be valid, and amount must be positive. Save rejected rows to %s and clean rows to %s.",
			"Check %s for missing id, duplicate id, invalid email, and negative amount; write bad rows to %s and valid rows to %s.",
		})
		return rawExample{
			tier: "v9_validation", category: "v9_validate_contract",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), quoteOrBareFile(rng, rej), quoteOrBareFile(rng, clean)),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called records",
				"validate records called valid_rows rejects rejected_rows:",
				"  required id",
				"  unique id",
				"  email email",
				"  positive amount",
				"save rejected_rows as csv in $STR1",
				fmt.Sprintf("save valid_rows as %s in $STR2", cleanFmt),
			},
		}

	case 8: // Data validation with min/max range & allow-list
		src := pick(rng, []string{"leads.csv", "scores.csv", "applicants.csv"})
		rej := pick(rng, []string{"invalid_leads.csv", "rejected_scores.csv"})
		clean := pick(rng, []string{"valid_leads.csv", "clean_scores.xlsx"})
		cleanFmt := "csv"
		if strings.HasSuffix(clean, ".xlsx") {
			cleanFmt = "xlsx"
		}
		tmpl := pick(rng, []string{
			"Validate %s ensuring score is between 0 and 100 and status is active or trial, saving rejected rows to %s and clean rows to %s.",
			"Check %s so score is 0 to 100 and status is allowed (active, trial); export invalid rows to %s and valid rows to %s.",
		})
		return rawExample{
			tier: "v9_validation", category: "v9_validate_bounds_enum",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), quoteOrBareFile(rng, rej), quoteOrBareFile(rng, clean)),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called records",
				"validate records called valid_rows rejects rejected_rows:",
				"  min score 0",
				"  max score 100",
				`  allow status in "active", "trial"`,
				"save rejected_rows as csv in $STR1",
				fmt.Sprintf("save valid_rows as %s in $STR2", cleanFmt),
			},
		}

	default: // Reusable recipe (`to <name> with file_path:`) + invocation
		recipe := pick(rng, []string{"clean_expenses", "prep_orders", "filter_sales", "triage_tickets"})
		inFile := pick(rng, []string{"q4.csv", "jan.csv", "orders.csv", "deals.csv"})
		outFile := pick(rng, []string{"clean_q4.xlsx", "clean_jan.json", "top_orders.pptx", "clean_deals.csv"})
		outFmt := "xlsx"
		switch {
		case strings.HasSuffix(outFile, ".json"):
			outFmt = "json"
		case strings.HasSuffix(outFile, ".pptx"):
			outFmt = "pptx"
		case strings.HasSuffix(outFile, ".csv"):
			outFmt = "csv"
		}
		dropVal := pick(rng, []string{"Draft", "Canceled", "Void"})
		sortCol := pick(rng, []string{"amount", "total", "price"})
		tmpl := pick(rng, []string{
			"Define a recipe called %s that takes a file, drops %q rows, sorts by %s descending, and returns the rows. Then run %s on %s and save to %s.",
			"Create a reusable function called %s that takes a file, excludes %q status rows, orders by %s highest first, and returns them. Run %s on %s and export to %s.",
		})
		return rawExample{
			tier: "v9_recipes", category: "v9_reusable_recipe",
			english: fmt.Sprintf(tmpl, recipe, dropVal, sortCol, recipe, quoteOrBareFile(rng, inFile), quoteOrBareFile(rng, outFile)),
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("to %s with file_path:", recipe),
				"  read file_path as csv called rows",
				"  keep rows where status != $STR0",
				fmt.Sprintf("  sort rows by %s descending", sortCol),
				"  return rows",
				fmt.Sprintf("call %s with $STR1 called recipe_result", recipe),
				fmt.Sprintf("save recipe_result as %s in $STR2", outFmt),
			},
		}
	}
}
