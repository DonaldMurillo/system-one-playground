package main

import (
	"fmt"
	"math/rand"
	"strings"
)

// genV10ScaleCommsCatalog generates diverse, sos.Check-verified v10 training
// examples covering Waves 16-22 frontiers:
//   - Bounded-memory chunked CSV/JSONL streaming (`stream csv|lines of json ... in chunks of N called chunk:` + `append chunk as ... to ...`)
//   - Fuzzy entity deduplication (`dedupe ... by <col> fuzzy 0.82 called ...`)
//   - Fuzzy entity joins with both shared and distinct left = right keys (`fuzzy join ... on <l> = <r> threshold 0.82 called ...`)
//   - Multi-file subfolder reconciliation with optional local catalog persistence (`read all ...` + `store ... in table ...` + `anti join ...`)
//   - Native `.mbox` email triage (`read ... as mbox` + `contains` + alphabetical sort)
//   - MIME email attachment extraction (`extract attachments from ... into ... called ...` + combine CSVs)
//   - Native RFC 5545 `.ics` calendar filtering & export (`read ... as ics` + `duration_minutes` + `save ... as ics`)
//   - Persistent local workspace table catalog (`store ... in table ... key ...`, `load table ... called ...`)
func genV10ScaleCommsCatalog(rng *rand.Rand) rawExample {
	switch rng.Intn(10) {
	case 0: // Chunked CSV or JSONL streaming -> filter -> append
		isJSONL := rng.Intn(2) == 0
		src := pick(rng, []string{"big_orders.csv", "events_100k.csv", "ledger_stream.csv"})
		readFmt := "csv"
		if isJSONL {
			src = pick(rng, []string{"tx_feed.jsonl", "telemetry_events.jsonl", "audit_stream.jsonl"})
			readFmt = "lines of json"
		}
		out := pick(rng, []string{"high_value.csv", "alerts_out.csv", "filtered_stream.csv"})
		batchSize := pick(rng, []int{3, 4, 100, 1000, 5000})
		field := pick(rng, []string{"amount", "latency_ms", "total"})
		thresh := pick(rng, []int{250, 500, 1000, 2500})
		tmpl := pick(rng, []string{
			"Stream %s in chunks of %d rows, keep rows where %s > %d, and append to %s.",
			"Stream %s in batches of %d rows at a time, keep only records where %s is greater than %d, and append the matching rows to %s.",
			"Process %s in chunks of %d, filter where %s > %d, and append as csv to %s.",
		})
		return rawExample{
			tier: "v10_scale", category: "v10_stream_chunks_append",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), batchSize, field, thresh, quoteOrBareFile(rng, out)),
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("stream %s $STR0 in chunks of $NUM0 called chunk:", readFmt),
				fmt.Sprintf("  keep chunk where %s > $NUM1", field),
				"  append chunk as csv to $STR1",
			},
		}

	case 1: // Fuzzy entity deduplication
		src := pick(rng, []string{"raw_vendors.csv", "suppliers_dirty.csv", "accounts_raw.csv"})
		out := pick(rng, []string{"clean_vendors.csv", "deduped_suppliers.xlsx", "unique_accounts.csv"})
		outFmt := "csv"
		if strings.HasSuffix(out, ".xlsx") {
			outFmt = "xlsx"
		}
		col := pick(rng, []string{"vendor_name", "company_name", "client_name", "supplier"})
		tmpl := pick(rng, []string{
			"Deduplicate %s by fuzzy-matching %s so Corp, LLC, and Inc variants collapse into one record. Save to %s.",
			"Remove fuzzy duplicates from %s by %s and export the cleaned list to %s.",
		})
		return rawExample{
			tier: "v10_fuzzy", category: "v10_fuzzy_dedupe",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), col, quoteOrBareFile(rng, out)),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called rows",
				fmt.Sprintf("dedupe rows by %s fuzzy 0.82 called deduped_rows", col),
				fmt.Sprintf("save deduped_rows as %s in $STR1", outFmt),
			},
		}

	case 2: // Fuzzy join with distinct left = right keys + descending sort
		f1 := pick(rng, []string{"ap_invoices.csv", "spend_raw.csv", "payments.csv"})
		f2 := pick(rng, []string{"vendor_master.csv", "supplier_directory.csv", "master_vendors.csv"})
		out := pick(rng, []string{"matched_invoices.xlsx", "matched_vendors.csv", "reconciled_ap.xlsx"})
		outFmt := "xlsx"
		if strings.HasSuffix(out, ".csv") {
			outFmt = "csv"
		}
		leftKey := pick(rng, []string{"vendor", "payee_name", "supplier_name"})
		rightKey := pick(rng, []string{"company_name", "vendor_legal_name", "legal_name"})
		amtCol := pick(rng, []string{"amount", "invoice_amount", "total"})
		tmpl := pick(rng, []string{
			"Fuzzy-match %s in %s against %s in %s, sort by %s descending, and save to %s.",
			"Fuzzy join %s with %s matching %s to %s, order by %s highest first, and export to %s.",
		})
		return rawExample{
			tier: "v10_fuzzy", category: "v10_fuzzy_join_distinct_keys",
			english: fmt.Sprintf(tmpl, leftKey, quoteOrBareFile(rng, f1), rightKey, quoteOrBareFile(rng, f2), amtCol, quoteOrBareFile(rng, out)),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called left_rows",
				"read $STR1 as csv called right_rows",
				fmt.Sprintf("fuzzy join left_rows with right_rows on %s = %s threshold 0.82 called fuzzy_matched", leftKey, rightKey),
				fmt.Sprintf("sort fuzzy_matched by %s descending", amtCol),
				fmt.Sprintf("save fuzzy_matched as %s in $STR2", outFmt),
			},
		}

	case 3: // Multi-file subfolder reconciliation + catalog persistence
		folder := pick(rng, []string{"regional_batches", "./branch_sales", "daily_exports"})
		master := pick(rng, []string{"master_ledger.csv", "hq_ledger.csv", "erp_master.csv"})
		out := pick(rng, []string{"missing_orders.csv", "unmatched_sales.csv", "reconcile_gaps.csv"})
		table := pick(rng, []string{"all_branch_sales", "regional_orders", "combined_batches"})
		key := pick(rng, []string{"order_id", "sale_id", "invoice_id"})
		amt := pick(rng, []string{"amount", "total"})
		tmpl := pick(rng, []string{
			"Read all CSV files inside %s, store them in catalog table %s, reconcile against %s on %s to find missing rows, sort descending by %s, and save to %s.",
			"Load all CSV files in %s, save to catalog as %s, anti join against %s on %s, sort by %s highest to lowest, and write to %s.",
		})
		return rawExample{
			tier: "v10_reconcile", category: "v10_folder_reconcile_catalog",
			english: fmt.Sprintf(tmpl, quoteLit(rng, folder), quoteLit(rng, table), quoteOrBareFile(rng, master), key, amt, quoteOrBareFile(rng, out)),
			kind:    "lower",
			maskedSOS: []string{
				"read all csv files in $STR0 called folder_rows",
				"store folder_rows in table $STR1",
				"read $STR2 as csv called master_rows",
				fmt.Sprintf("anti join folder_rows with master_rows on %s called reconciled_rows", key),
				fmt.Sprintf("sort reconciled_rows by %s descending", amt),
				"save reconciled_rows as csv in $STR3",
			},
		}

	case 4: // Native .mbox email triage (contains + alphabetical sort)
		src := pick(rng, []string{"support_inbox.mbox", "ops_mail.mbox", "escalations.mbox"})
		out := pick(rng, []string{"urgent_tickets.csv", "flagged_emails.json", "escalated_mail.csv"})
		outFmt := "csv"
		if strings.HasSuffix(out, ".json") {
			outFmt = "json"
		}
		needle := pick(rng, []string{"URGENT", "OUTAGE", "ESCALATION", "INVOICE"})
		tmpl := pick(rng, []string{
			"Open %s, keep only emails whose subject contains %q, sort by sender alphabetically, and save to %s.",
			"Read %s as mbox, filter emails where subject contains %q, sort by from ascending, and export to %s.",
		})
		return rawExample{
			tier: "v10_comms", category: "v10_mbox_triage",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), needle, quoteOrBareFile(rng, out)),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as mbox called emails",
				"keep emails where subject contains $STR1",
				"sort emails by from ascending",
				fmt.Sprintf("save emails as %s in $STR2", outFmt),
			},
		}

	case 5: // Email MIME attachment extraction + combine + clean
		src := pick(rng, []string{"vendor_batches.mbox", "monthly_inbox.mbox", "finance_mail.eml"})
		dst := pick(rng, []string{"./extracted_batches", "./attachments", "./pulled_csvs"})
		out := pick(rng, []string{"combined_shipments.csv", "merged_attachments.csv", "clean_batches.csv"})
		col := pick(rng, []string{"units", "quantity", "amount"})
		sortCol := pick(rng, []string{"order_id", "invoice_id", "sku"})
		tmpl := pick(rng, []string{
			"Extract all CSV attachments from %s into %s, combine all extracted CSV files, remove rows where %s is 0 or less, sort by %s, and save to %s.",
			"Pull attachments from %s into %s, read all CSV files there, keep rows where %s > 0, sort by %s ascending, and write to %s.",
		})
		return rawExample{
			tier: "v10_comms", category: "v10_extract_attachments_combine",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), quoteLit(rng, dst), col, sortCol, quoteOrBareFile(rng, out)),
			kind:    "lower",
			maskedSOS: []string{
				"extract attachments from $STR0 into $STR1 called extracted_attachments",
				"read all csv files in $STR1 called attachment_rows",
				fmt.Sprintf("keep attachment_rows where %s > 0", col),
				fmt.Sprintf("sort attachment_rows by %s ascending", sortCol),
				"save attachment_rows as csv in $STR2",
			},
		}

	case 6: // Native .ics calendar filter & export
		src := pick(rng, []string{"exec_calendar.ics", "team_calendar.ics", "meetings.ics"})
		out := pick(rng, []string{"exec_long_meetings.ics", "long_meetings.ics", "filtered_cal.ics"})
		mins := pick(rng, []int{30, 45, 60, 90})
		tmpl := pick(rng, []string{
			"Read %s, keep only confirmed meetings that last longer than %d minutes, sort from longest to shortest duration, and export to %s.",
			"Open %s, filter for CONFIRMED events with duration_minutes > %d, sort by duration_minutes descending, and save to %s.",
		})
		return rawExample{
			tier: "v10_comms", category: "v10_ics_filter_export",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), mins, quoteOrBareFile(rng, out)),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as ics called events",
				`keep events where status == "CONFIRMED" and duration_minutes > $NUM0`,
				"sort events by duration_minutes descending",
				"save events as ics in $STR1",
			},
		}

	case 7: // Local workspace table catalog upsert
		src := pick(rng, []string{"jan_accounts.csv", "feb_accounts.csv", "vendors_batch.csv", "customers_delta.csv"})
		tbl := pick(rng, []string{"client_accounts", "vendors", "customers", "orders_catalog"})
		key := pick(rng, []string{"account_id", "vendor_id", "customer_id", "order_id"})
		tmpl := pick(rng, []string{
			"Read %s and upsert it into the local catalog table %s keyed by %s.",
			"Merge %s into the %s catalog table using %s so existing rows update and new ones are inserted.",
			"Load %s and store it in local catalog table %s matching records by %s.",
		})
		return rawExample{
			tier: "v10_catalog", category: "v10_catalog_upsert",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), quoteLit(rng, tbl), key),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called rows",
				fmt.Sprintf("store rows in table $STR1 key %s", key),
			},
		}

	case 8: // Local workspace table catalog load + filter + sort + save
		tbl := pick(rng, []string{"client_accounts", "vendors", "customers"})
		out := pick(rng, []string{"active_enterprise.csv", "gold_vendors.xlsx", "top_accounts.csv"})
		outFmt := "csv"
		if strings.HasSuffix(out, ".xlsx") {
			outFmt = "xlsx"
		}
		tierVal := pick(rng, []string{"Enterprise", "Gold", "Strategic"})
		sortCol := pick(rng, []string{"annual_arr", "spend", "revenue"})
		tmpl := pick(rng, []string{
			"Pull the %s table from the local catalog, keep rows where tier is %q, sort by %s descending, and save to %s.",
			"Load catalog table %s, filter tier == %q, sort by %s highest to lowest, and export to %s.",
		})
		return rawExample{
			tier: "v10_catalog", category: "v10_catalog_query",
			english: fmt.Sprintf(tmpl, quoteLit(rng, tbl), tierVal, sortCol, quoteOrBareFile(rng, out)),
			kind:    "lower",
			maskedSOS: []string{
				"load table $STR0 called catalog_rows",
				"keep catalog_rows where tier == $STR1",
				fmt.Sprintf("sort catalog_rows by %s descending", sortCol),
				fmt.Sprintf("save catalog_rows as %s in $STR2", outFmt),
			},
		}

	default: // Cross-format dual executive bundle (.xlsx + .pptx) from messy CSV
		src := pick(rng, []string{"q1_expenses_raw.csv", "spend_export.csv", "dept_costs.csv"})
		outX := pick(rng, []string{"q1_spend_summary.xlsx", "dept_summary.xlsx"})
		outP := pick(rng, []string{"q1_spend_briefing.pptx", "dept_briefing.pptx"})
		grp := pick(rng, []string{"department", "region", "category"})
		amt := pick(rng, []string{"amount", "spend", "cost"})
		tmpl := pick(rng, []string{
			"Read %s, drop Canceled or Draft rows, group total %s by %s sorted highest to lowest, and export to both %s and %s.",
			"Clean %s, exclude Canceled and Draft entries, sum %s by %s descending, and save to %s and %s.",
		})
		return rawExample{
			tier: "v10_bundle", category: "v10_dual_xlsx_pptx_bundle",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), amt, grp, quoteOrBareFile(rng, outX), quoteOrBareFile(rng, outP)),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called rows",
				`keep rows where status != "Canceled" and status != "Draft"`,
				fmt.Sprintf("group rows by %s called grouped", grp),
				"make summary empty list",
				"for each grp in grouped:",
				fmt.Sprintf("  make grp_total round (sum of %s in grp.items) to 2 decimals", amt),
				fmt.Sprintf(`  append {%q: grp.key, "total": grp_total} to summary`, grp),
				"sort summary by total descending",
				"save summary as xlsx in $STR1",
				"save summary as pptx in $STR2",
			},
		}
	}
}
