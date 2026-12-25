package main

import (
	"fmt"
	"math/rand"
	"strings"
)

// genV11OODParaphrase generates combinatorially diverse, messy, colloquial,
// output-first, arrow-shorthand, and conversational English examples so Pass-2
// generalizes to genuinely unseen human phrasings without adding Pass-1 regexes.
// All filenames/columns are disjoint from the held-out live_v11_ood_test.go benchmark.
func genV11OODParaphrase(rng *rand.Rand) rawExample {
	opener := pick(rng, []string{
		"", "", "hey ", "hey can u ", "hey can you ", "quick favor: ",
		"please ", "could you ", "yo ", "can we ", "hi, please ",
	})
	closer := pick(rng, []string{
		"", "", ".", " thx", " thanks!", " please", " asap",
	})
	wrap := func(s string) string {
		res := strings.TrimSpace(opener + s)
		if closer != "" && !strings.HasSuffix(res, ".") && !strings.HasSuffix(res, "!") {
			res += closer
		}
		return res
	}

	switch rng.Intn(12) {
	case 0: // Slack/casual filter + sort + save (CSV/XLSX)
		src := pick(rng, []string{"q1_budget.csv", "expense_log.csv", "sales_dump.csv", "orders_raw.csv", "payroll_oct.csv"})
		out := pick(rng, []string{"big_items.xlsx", "top_orders.xlsx", "filtered_budget.csv", "clean_expenses.xlsx", "high_sales.csv"})
		outFmt := "csv"
		if strings.HasSuffix(out, ".xlsx") {
			outFmt = "xlsx"
		}
		col := pick(rng, []string{"price", "total", "budget", "revenue", "spend"})
		thresh := pick(rng, []int{50, 100, 250, 500, 1000, 2500})
		grab := pick(rng, []string{"grab", "pull", "open up", "load up", "take", "read"})
		drop := pick(rng, []string{
			fmt.Sprintf("ditch anything with %s under %d", col, thresh),
			fmt.Sprintf("drop anything where %s is below %d", col, thresh),
			fmt.Sprintf("toss rows with %s less than %d", col, thresh),
			fmt.Sprintf("skip stuff with %s under %d bucks", col, thresh),
			fmt.Sprintf("only keep rows with %s >= %d", col, thresh),
		})
		sortPhrase := pick(rng, []string{
			fmt.Sprintf("put the biggest %s first", col),
			fmt.Sprintf("rank highest %s at the top", col),
			fmt.Sprintf("sort biggest %s first", col),
			fmt.Sprintf("order by %s descending", col),
		})
		spit := pick(rng, []string{"spit out", "dump into", "write out", "export to", "save to", "output"})
		eng := wrap(fmt.Sprintf("%s %s, %s, %s, and %s %s", grab, quoteOrBareFile(rng, src), drop, sortPhrase, spit, quoteOrBareFile(rng, out)))
		return rawExample{
			tier: "v11_ood", category: "v11_slack_filter_sort_save",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called rows",
				fmt.Sprintf("keep rows where %s >= $NUM0", col),
				fmt.Sprintf("sort rows by %s descending", col),
				fmt.Sprintf("save rows as %s in $STR1", outFmt),
			},
		}

	case 1: // Output-first inverted clause order ($STR0 = output, $STR1 = input!)
		src := pick(rng, []string{"raw_prospects.csv", "all_deals.csv", "full_catalog.csv", "inbound_signups.csv"})
		out := pick(rng, []string{"qualified_deals.csv", "top_prospects.xlsx", "hot_signups.csv", "shortlist.csv"})
		outFmt := "csv"
		if strings.HasSuffix(out, ".xlsx") {
			outFmt = "xlsx"
		}
		col := pick(rng, []string{"rating", "deal_size", "points", "value", "rank_score"})
		thresh := pick(rng, []int{50, 75, 100, 500, 1000})
		opEng, opSOS := ">=", ">="
		if rng.Intn(2) == 1 {
			opEng, opSOS = "above", ">"
		}
		dirEng, dirSOS := "descending", "descending"
		if rng.Intn(3) == 0 {
			dirEng, dirSOS = "ascending", "ascending"
		}
		tmpl := pick(rng, []string{
			"Make me a clean %s from %s with only rows where %s %s %d sorted by %s %s",
			"Build %s out of %s keeping only %s %s %d ordered by %s %s",
			"I need %s generated from %s (only rows where %s %s %d, sorted %s by %s)",
			"Create %s from %s filtered to %s %s %d and sorted by %s %s",
		})
		var eng string
		if strings.Contains(tmpl, "(only rows") {
			eng = wrap(fmt.Sprintf(tmpl, quoteOrBareFile(rng, out), quoteOrBareFile(rng, src), col, opEng, thresh, dirEng, col))
		} else {
			eng = wrap(fmt.Sprintf(tmpl, quoteOrBareFile(rng, out), quoteOrBareFile(rng, src), col, opEng, thresh, col, dirEng))
		}
		return rawExample{
			tier: "v11_ood", category: "v11_output_first_pipeline",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR1 as csv called rows",
				fmt.Sprintf("keep rows where %s %s $NUM0", col, opSOS),
				fmt.Sprintf("sort rows by %s %s", col, dirSOS),
				fmt.Sprintf("save rows as %s in $STR0", outFmt),
			},
		}

	case 2: // Telegraphic arrow / pipe shorthand
		src := pick(rng, []string{"bugs.csv", "incidents.csv", "claims.csv", "cases.csv"})
		out := pick(rng, []string{"sev1_bugs.csv", "urgent_cases.csv", "open_claims.xlsx", "escalations.csv"})
		outFmt := "csv"
		if strings.HasSuffix(out, ".xlsx") {
			outFmt = "xlsx"
		}
		filterCol := pick(rng, []string{"severity", "status", "tier", "stage"})
		filterVal := pick(rng, []string{"critical", "urgent", "open", "blocked", "escalated"})
		sortCol := pick(rng, []string{"days_open", "hours_waiting", "impact", "cost"})
		sep := pick(rng, []string{" -> ", " => ", " | "})
		eng := fmt.Sprintf("%s%skeep %s == %q%ssort by %s descending%s%s",
			quoteOrBareFile(rng, src), sep, filterCol, filterVal, sep, sortCol, sep, quoteOrBareFile(rng, out))
		return rawExample{
			tier: "v11_ood", category: "v11_arrow_shorthand",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called rows",
				fmt.Sprintf("keep rows where %s == $STR1", filterCol),
				fmt.Sprintf("sort rows by %s descending", sortCol),
				fmt.Sprintf("save rows as %s in $STR2", outFmt),
			},
		}

	case 3: // Casual fuzzy deduplication
		src := pick(rng, []string{"vendor_list.csv", "dirty_accounts.csv", "partner_names.csv", "crm_raw.csv"})
		out := pick(rng, []string{"clean_vendors.csv", "deduped_accounts.xlsx", "unique_partners.csv", "crm_clean.csv"})
		outFmt := "csv"
		if strings.HasSuffix(out, ".xlsx") {
			outFmt = "xlsx"
		}
		col := pick(rng, []string{"org_name", "account_name", "supplier_name", "business_name"})
		grab := pick(rng, []string{"grab", "take", "load", "pull"})
		verb := pick(rng, []string{
			fmt.Sprintf("collapse near-duplicates on %s using fuzzy matching", col),
			fmt.Sprintf("smush lookalike %s entries together with fuzzy dedupe", col),
			fmt.Sprintf("dedupe similar %s names fuzzily", col),
			fmt.Sprintf("merge near-dupe rows by %s", col),
		})
		spit := pick(rng, []string{"dump the result into", "spit out", "save to", "export to", "write to"})
		eng := wrap(fmt.Sprintf("%s %s, %s, and %s %s", grab, quoteOrBareFile(rng, src), verb, spit, quoteOrBareFile(rng, out)))
		return rawExample{
			tier: "v11_ood", category: "v11_casual_fuzzy_dedupe",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called rows",
				fmt.Sprintf("dedupe rows by %s fuzzy 0.82 called deduped_rows", col),
				fmt.Sprintf("save deduped_rows as %s in $STR1", outFmt),
			},
		}

	case 4: // Casual local table catalog stash / upsert
		src := pick(rng, []string{"weekly_stats.csv", "inventory_feed.csv", "warehouse_counts.csv", "sku_prices.csv"})
		tbl := pick(rng, []string{"metrics_db", "inventory_store", "sku_catalog", "ops_ledger"})
		key := pick(rng, []string{"sku_id", "record_id", "item_code", "entry_id"})
		tmpl := pick(rng, []string{
			"pull %s and stash it in local table %q using %s as the key",
			"grab %s and save it into catalog table %q keyed on %s",
			"ingest %s into the local table %q with primary key %s",
			"load %s and upsert into local catalog %q by %s",
		})
		eng := wrap(fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), tbl, key))
		return rawExample{
			tier: "v11_ood", category: "v11_casual_catalog_stash",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called rows",
				fmt.Sprintf("store rows in table $STR1 key %s", key),
			},
		}

	case 5: // Casual .ics calendar filter & export
		src := pick(rng, []string{"ops_events.ics", "eng_calendar.ics", "meetings_q2.ics", "exec_schedule.ics"})
		out := pick(rng, []string{"deep_dives.ics", "long_sessions.ics", "filtered_cal.ics", "major_meetings.ics"})
		mins := pick(rng, []int{30, 45, 60, 90})
		tmpl := pick(rng, []string{
			"check %s, only care about events with duration_minutes > %d, sort longest duration_minutes first, and save as %s",
			"look through %s, keep meetings with duration_minutes > %d, put longest duration_minutes at the top, and dump to %s",
			"pull events from %s where duration_minutes > %d, order by duration_minutes descending, and export to %s",
		})
		eng := wrap(fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), mins, quoteOrBareFile(rng, out)))
		return rawExample{
			tier: "v11_ood", category: "v11_casual_ics_filter",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as ics called events",
				"keep events where duration_minutes > $NUM0",
				"sort events by duration_minutes descending",
				"save events as ics in $STR1",
			},
		}

	case 6: // Casual .mbox email triage
		src := pick(rng, []string{"team_mail.mbox", "billing_inbox.mbox", "helpdesk.mbox", "alerts_archive.mbox"})
		out := pick(rng, []string{"matched_mail.csv", "flagged_emails.csv", "triage_out.csv"})
		kw := pick(rng, []string{"invoice", "chargeback", "outage", "escalation", "urgent"})
		tmpl := pick(rng, []string{
			"dig through %s, only keep emails where subject contains %q, sort by sender ascending, and export to %s",
			"scan %s for messages where subject contains %q, sort by sender ascending, and dump into %s",
			"pull emails from %s with subject containing %q, order by sender ascending, and write to %s",
		})
		eng := wrap(fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), kw, quoteOrBareFile(rng, out)))
		return rawExample{
			tier: "v11_ood", category: "v11_casual_mbox_triage",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as mbox called emails",
				"keep emails where subject contains $STR1",
				"sort emails by sender ascending",
				"save emails as csv in $STR2",
			},
		}

	case 7: // Casual group & aggregate
		src := pick(rng, []string{"ledger_q3.csv", "store_sales.csv", "branch_spend.csv", "billing_rows.csv"})
		out := pick(rng, []string{"region_summary.csv", "team_totals.csv", "rollup_out.xlsx", "category_sums.csv"})
		outFmt := "csv"
		if strings.HasSuffix(out, ".xlsx") {
			outFmt = "xlsx"
		}
		dim := pick(rng, []string{"region", "team", "branch", "category", "cost_center"})
		metric := pick(rng, []string{"revenue", "spend", "cost", "total", "sales"})
		tmpl := pick(rng, []string{
			"take %s, break down total %s per %s, and write the summary to %s",
			"grab %s, roll up %s by %s, and dump the totals into %s",
			"from %s compute total %s for each %s and spit out %s",
		})
		eng := wrap(fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), metric, dim, quoteOrBareFile(rng, out)))
		return rawExample{
			tier: "v11_ood", category: "v11_casual_group_sum",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called rows",
				fmt.Sprintf("group rows by %s called grouped_rows", dim),
				fmt.Sprintf("save grouped_rows as %s in $STR1", outFmt),
			},
		}

	case 8: // Casual chunked streaming (JSONL or CSV)
		isJSONL := rng.Intn(2) == 0
		src := pick(rng, []string{"stream_clicks.jsonl", "api_traces.jsonl", "sensor_feed.jsonl"})
		readFmt := "lines of json"
		if !isJSONL {
			src = pick(rng, []string{"huge_ledger.csv", "raw_events_big.csv", "tx_archive.csv"})
			readFmt = "csv"
		}
		out := pick(rng, []string{"slow_calls.csv", "flagged_stream.csv", "anomalies.csv"})
		batch := pick(rng, []int{100, 250, 500, 1000, 2000})
		col := pick(rng, []string{"duration_ms", "elapsed_ms", "response_ms", "amount"})
		thresh := pick(rng, []int{150, 250, 500, 1000})
		tmpl := pick(rng, []string{
			"feed %s through in batches of %d, keep entries where %s > %d, and append them to %s",
			"stream %s %d rows at a time, only keep rows where %s > %d, and append to %s",
			"process %s in chunks of %d, filter where %s > %d, and append matches to %s",
		})
		eng := wrap(fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), batch, col, thresh, quoteOrBareFile(rng, out)))
		return rawExample{
			tier: "v11_ood", category: "v11_casual_chunk_stream",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("stream %s $STR0 in chunks of $NUM0 called chunk:", readFmt),
				fmt.Sprintf("  keep chunk where %s > $NUM1", col),
				"  append chunk as csv to $STR1",
			},
		}

	case 9: // Casual validation & rejects split
		src := pick(rng, []string{"imports_raw.csv", "customer_upload.csv", "orders_batch.csv"})
		good := pick(rng, []string{"valid_rows.csv", "clean_imports.csv"})
		bad := pick(rng, []string{"bad_rows.csv", "rejected_imports.csv"})
		reqCol := pick(rng, []string{"email", "customer_id", "account_code"})
		numCol := pick(rng, []string{"amount", "quantity", "price"})
		tmpl := pick(rng, []string{
			"double-check %s so %s is not empty and %s is positive, send good rows to %s and rejects to %s",
			"validate %s requiring non-empty %s and positive %s, saving valid rows to %s and bad rows to %s",
		})
		eng := wrap(fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), reqCol, numCol, quoteOrBareFile(rng, good), quoteOrBareFile(rng, bad)))
		return rawExample{
			tier: "v11_ood", category: "v11_casual_validate_rejects",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called rows",
				"validate rows called valid_rows rejects rejected_rows:",
				fmt.Sprintf("  required %s", reqCol),
				fmt.Sprintf("  positive %s", numCol),
				"save valid_rows as csv in $STR1",
				"save rejected_rows as csv in $STR2",
			},
		}

	case 10: // Casual fuzzy join
		f1 := pick(rng, []string{"bills_raw.csv", "po_lines.csv", "remittances.csv"})
		f2 := pick(rng, []string{"approved_vendors.csv", "supplier_list.csv", "payee_master.csv"})
		out := pick(rng, []string{"reconciled_bills.xlsx", "matched_pos.csv"})
		outFmt := "csv"
		if strings.HasSuffix(out, ".xlsx") {
			outFmt = "xlsx"
		}
		lcol := pick(rng, []string{"vendor_name", "payee", "supplier"})
		rcol := pick(rng, []string{"legal_name", "canonical_name", "vendor_name"})
		tmpl := pick(rng, []string{
			"reconcile %s against %s by fuzzy-matching %s to %s and dump the matches to %s",
			"fuzzy join %s with %s matching %s = %s and export to %s",
		})
		eng := wrap(fmt.Sprintf(tmpl, quoteOrBareFile(rng, f1), quoteOrBareFile(rng, f2), lcol, rcol, quoteOrBareFile(rng, out)))
		return rawExample{
			tier: "v11_ood", category: "v11_casual_fuzzy_join",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called left_rows",
				"read $STR1 as csv called right_rows",
				fmt.Sprintf("fuzzy join left_rows with right_rows on %s = %s threshold 0.82 called matched", lcol, rcol),
				fmt.Sprintf("save matched as %s in $STR2", outFmt),
			},
		}

	default: // Genuinely underspecified / vague messy requests -> NEEDS_INFO
		vague := pick(rng, []string{
			"clean up the file and send it over",
			"fix the spreadsheet and export the good stuff",
			"sort that report and save it somewhere",
			"pull the numbers and put them in a nicer format",
			"filter the data for the important records",
			"reconcile our files and send out a summary",
		})
		msg := pick(rng, []string{
			"specify the input file path, filtering or transformation rules, and output destination path",
			"specify which input file to read, what rules to apply, and where to save the output",
		})
		return rawExample{
			tier: "v11_ood", category: "v11_casual_needs_info",
			english: wrap(vague),
			kind:    "needs_info",
			reason:  msg,
		}
	}
}
