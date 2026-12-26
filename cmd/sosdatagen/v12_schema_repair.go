package main

import (
	"fmt"
	"math/rand"
	"strings"
)

// genV12SchemaRepair generates verified training examples for:
//   - Schema-grounded messy English where business nouns ("revenue", "company",
//     "email", "date") must resolve to exact column names provided in RECORDS:
//   - Bounded 1-step local self-repair (PREVIOUS + REPAIR_ERROR -> fixed LOWER:)
//   - Multi-sentence messy office paragraphs lowering into clean 4-6 line pipelines.
func genV12SchemaRepair(rng *rand.Rand) rawExample {
	switch rng.Intn(8) {
	case 0: // Schema-grounded numeric filter + sort + save
		src := pick(rng, []string{"orders_q1.csv", "deals_export.csv", "sales_feed.csv", "billing_log.csv"})
		stem := strings.TrimSuffix(src, ".csv")
		out := pick(rng, []string{"top_deals.xlsx", "big_orders.csv", "high_rev.xlsx"})
		outFmt := "csv"
		if strings.HasSuffix(out, ".xlsx") {
			outFmt = "xlsx"
		}
		numCol := pick(rng, []string{"total_usd", "gross_rev", "deal_value", "net_amount", "arr_usd"})
		bizWord := pick(rng, []string{"revenue", "total", "value", "amount", "sales"})
		thresh := pick(rng, []int{250, 500, 1000, 2500, 5000})
		tmpl := pick(rng, []string{
			"grab %s, keep rows where %s is over %d, put the biggest %s first, and dump to %s",
			"open %s, only keep records with %s above %d, sort highest %s first, and export to %s",
			"pull %s, filter for %s > %d, rank descending by %s, and save as %s",
		})
		return rawExample{
			tier: "v12_schema", category: "v12_schema_numeric_filter_sort",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), bizWord, thresh, bizWord, quoteOrBareFile(rng, out)),
			records: map[string][]string{stem: {"record_id", "customer_org", numCol, "status"}},
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called rows",
				fmt.Sprintf("keep rows where %s > $NUM0", numCol),
				fmt.Sprintf("sort rows by %s descending", numCol),
				fmt.Sprintf("save rows as %s in $STR1", outFmt),
			},
		}

	case 1: // Schema-grounded fuzzy dedupe using RECORDS column
		src := pick(rng, []string{"vendors_dirty.csv", "clients_raw.csv", "accounts_dump.csv"})
		stem := strings.TrimSuffix(src, ".csv")
		out := pick(rng, []string{"vendors_clean.csv", "unique_clients.xlsx", "clean_accounts.csv"})
		outFmt := "csv"
		if strings.HasSuffix(out, ".xlsx") {
			outFmt = "xlsx"
		}
		orgCol := pick(rng, []string{"org_legal_name", "company_title", "vendor_label", "client_org"})
		bizWord := pick(rng, []string{"company", "vendor", "organization", "client name"})
		tmpl := pick(rng, []string{
			"grab %s, collapse near-duplicate %s rows with fuzzy matching, and save to %s",
			"clean up fuzzy duplicates by %s in %s and export to %s",
		})
		var eng string
		if strings.HasPrefix(tmpl, "clean") {
			eng = fmt.Sprintf(tmpl, bizWord, quoteOrBareFile(rng, src), quoteOrBareFile(rng, out))
		} else {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), bizWord, quoteOrBareFile(rng, out))
		}
		return rawExample{
			tier: "v12_schema", category: "v12_schema_fuzzy_dedupe",
			english: eng,
			records: map[string][]string{stem: {"acct_id", orgCol, "region", "tier"}},
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called rows",
				fmt.Sprintf("dedupe rows by %s fuzzy 0.82 called deduped_rows", orgCol),
				fmt.Sprintf("save deduped_rows as %s in $STR1", outFmt),
			},
		}

	case 2: // Schema-grounded validation with rejects split
		src := pick(rng, []string{"contacts_raw.csv", "leads_import.csv", "members_upload.csv"})
		stem := strings.TrimSuffix(src, ".csv")
		good := pick(rng, []string{"clean_contacts.csv", "valid_leads.csv"})
		bad := pick(rng, []string{"bad_contacts.csv", "rejected_leads.csv"})
		emailCol := pick(rng, []string{"work_email", "contact_email", "email_addr"})
		numCol := pick(rng, []string{"invoice_usd", "balance_amt", "order_total"})
		tmpl := pick(rng, []string{
			"check %s so email is required and amount is positive, writing clean rows to %s and bad ones to %s",
			"validate %s requiring non-empty email and positive amount; save valid rows to %s and rejects to %s",
		})
		return rawExample{
			tier: "v12_schema", category: "v12_schema_validate",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), quoteOrBareFile(rng, good), quoteOrBareFile(rng, bad)),
			records: map[string][]string{stem: {"row_id", emailCol, numCol, "owner"}},
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called rows",
				"validate rows called valid_rows rejects rejected_rows:",
				fmt.Sprintf("  required %s", emailCol),
				fmt.Sprintf("  positive %s", numCol),
				"save valid_rows as csv in $STR1",
				"save rejected_rows as csv in $STR2",
			},
		}

	case 3: // Multi-sentence messy office paragraph -> filter + sort + save + catalog stash
		src := pick(rng, []string{"monthly_ap.csv", "spend_batch.csv", "po_export.csv", "q3_bills.csv", "vendor_invoices.csv", "expense_sheet.csv"})
		stem := strings.TrimSuffix(src, ".csv")
		out := pick(rng, []string{"approved_ap.xlsx", "clean_spend.xlsx", "po_summary.csv", "filtered_bills.xlsx", "final_expenses.csv"})
		outFmt := "csv"
		if strings.HasSuffix(out, ".xlsx") {
			outFmt = "xlsx"
		}
		tbl := pick(rng, []string{"ap_ledger", "spend_catalog", "po_history", "bills_db", "expense_store", "finance_log"})
		keyCol := pick(rng, []string{"po_id", "invoice_id", "batch_id", "bill_id", "entry_id"})
		numCol := pick(rng, []string{"amount", "total_usd", "spend", "cost_usd", "gross_amt"})
		thresh := pick(rng, []int{50, 100, 250, 500, 1000, 2500})
		s1 := pick(rng, []string{
			fmt.Sprintf("First open %s.", quoteOrBareFile(rng, src)),
			fmt.Sprintf("Start by loading %s.", quoteOrBareFile(rng, src)),
			fmt.Sprintf("Grab %s first.", quoteOrBareFile(rng, src)),
		})
		s2 := pick(rng, []string{
			fmt.Sprintf("Keep only rows where %s >= %d and sort by %s descending.", numCol, thresh, numCol),
			fmt.Sprintf("Drop anything with %s under %d and order highest %s first.", numCol, thresh, numCol),
			fmt.Sprintf("Filter to %s >= %d and rank by %s descending.", numCol, thresh, numCol),
		})
		s3 := pick(rng, []string{
			fmt.Sprintf("Finally export to %s and stash it in local table %q keyed by %s.", quoteOrBareFile(rng, out), tbl, keyCol),
			fmt.Sprintf("Then save the result to %s and upsert into catalog table %q using %s as the key.", quoteOrBareFile(rng, out), tbl, keyCol),
			fmt.Sprintf("Write that out to %s and also store it in local table %q keyed on %s.", quoteOrBareFile(rng, out), tbl, keyCol),
		})
		eng := s1 + " " + s2 + " " + s3
		return rawExample{
			tier: "v12_multis", category: "v12_multisentence_pipeline_catalog",
			english: eng,
			records: map[string][]string{stem: {keyCol, "vendor", numCol, "status"}},
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called rows",
				fmt.Sprintf("keep rows where %s >= $NUM0", numCol),
				fmt.Sprintf("sort rows by %s descending", numCol),
				fmt.Sprintf("save rows as %s in $STR1", outFmt),
				fmt.Sprintf("store rows in table $STR2 key %s", keyCol),
			},
		}

	case 4: // Self-repair A: invalid filter/else keyword -> canonical keep
		src := pick(rng, []string{"orders.csv", "txns.csv", "sales_data.csv"})
		out := pick(rng, []string{"big_txns.csv", "filtered.xlsx", "out.csv"})
		outFmt := "csv"
		if strings.HasSuffix(out, ".xlsx") {
			outFmt = "xlsx"
		}
		col := pick(rng, []string{"amount", "cost", "total", "price"})
		thresh := pick(rng, []int{100, 250, 500, 1000})
		badVerb := pick(rng, []string{"filter", "select", "where"})
		return rawExample{
			tier: "v12_repair", category: "v12_repair_bad_filter_verb",
			english: fmt.Sprintf("grab %s, ditch anything with %s under %d, and dump to %s", quoteOrBareFile(rng, src), col, thresh, quoteOrBareFile(rng, out)),
			kind:    "lower",
			repairPrev: []string{
				"read $STR0 as csv called rows",
				fmt.Sprintf("%s rows where %s >= $NUM0", badVerb, col),
				fmt.Sprintf("save rows as %s in $STR1", outFmt),
			},
			repairErr: fmt.Sprintf("unknown construction: %s rows where %s >= %d", badVerb, col, thresh),
			maskedSOS: []string{
				"read $STR0 as csv called rows",
				fmt.Sprintf("keep rows where %s >= $NUM0", col),
				fmt.Sprintf("save rows as %s in $STR1", outFmt),
			},
		}

	case 5: // Self-repair B: invalid save syntax ("save rows to $STR1") -> "save rows as <fmt> in $STR1"
		src := pick(rng, []string{"leads.csv", "deals.csv", "records.csv"})
		out := pick(rng, []string{"top_leads.xlsx", "clean_deals.csv", "sorted_out.csv"})
		outFmt := "csv"
		if strings.HasSuffix(out, ".xlsx") {
			outFmt = "xlsx"
		}
		col := pick(rng, []string{"score", "amount", "priority_num"})
		return rawExample{
			tier: "v12_repair", category: "v12_repair_save_syntax",
			english: fmt.Sprintf("take %s, sort by %s descending, and spit out %s", quoteOrBareFile(rng, src), col, quoteOrBareFile(rng, out)),
			kind:    "lower",
			repairPrev: []string{
				"read $STR0 as csv called rows",
				fmt.Sprintf("sort rows by %s descending", col),
				"save rows to $STR1",
			},
			repairErr: fmt.Sprintf("unknown construction: save rows to %q", out),
			maskedSOS: []string{
				"read $STR0 as csv called rows",
				fmt.Sprintf("sort rows by %s descending", col),
				fmt.Sprintf("save rows as %s in $STR1", outFmt),
			},
		}

	case 6: // Self-repair C: wrong validate block header -> canonical `validate rows called ... rejects ...:`
		src := pick(rng, []string{"upload.csv", "customers.csv", "ap_rows.csv"})
		good := pick(rng, []string{"good.csv", "valid_out.csv"})
		bad := pick(rng, []string{"bad.csv", "rejects_out.csv"})
		reqCol := pick(rng, []string{"email", "id", "sku"})
		numCol := pick(rng, []string{"amount", "price", "qty"})
		return rawExample{
			tier: "v12_repair", category: "v12_repair_validate_block",
			english: fmt.Sprintf("validate %s requiring non-empty %s and positive %s, saving valid to %s and rejects to %s", quoteOrBareFile(rng, src), reqCol, numCol, quoteOrBareFile(rng, good), quoteOrBareFile(rng, bad)),
			kind:    "lower",
			repairPrev: []string{
				"read $STR0 as csv called rows",
				"validate rows into valid_rows and rejected_rows:",
				fmt.Sprintf("  require %s is not empty", reqCol),
				fmt.Sprintf("  require %s > 0", numCol),
				"save valid_rows as csv in $STR1",
				"save rejected_rows as csv in $STR2",
			},
			repairErr: "unknown construction: validate rows into valid_rows and rejected_rows:",
			maskedSOS: []string{
				"read $STR0 as csv called rows",
				"validate rows called valid_rows rejects rejected_rows:",
				fmt.Sprintf("  required %s", reqCol),
				fmt.Sprintf("  positive %s", numCol),
				"save valid_rows as csv in $STR1",
				"save rejected_rows as csv in $STR2",
			},
		}

	default: // Self-repair D: undefined variable mismatch (`items` vs `rows`) -> fixed consistent var
		src := pick(rng, []string{"catalog.csv", "items_raw.csv", "metrics.csv"})
		out := pick(rng, []string{"filtered_out.csv", "result.xlsx"})
		outFmt := "csv"
		if strings.HasSuffix(out, ".xlsx") {
			outFmt = "xlsx"
		}
		col := pick(rng, []string{"price", "amount", "score"})
		thresh := pick(rng, []int{50, 100, 300, 500})
		return rawExample{
			tier: "v12_repair", category: "v12_repair_var_mismatch",
			english: fmt.Sprintf("pull %s, only keep rows where %s > %d, and export to %s", quoteOrBareFile(rng, src), col, thresh, quoteOrBareFile(rng, out)),
			kind:    "lower",
			repairPrev: []string{
				"read $STR0 as csv called rows",
				fmt.Sprintf("keep items where %s > $NUM0", col),
				fmt.Sprintf("save items as %s in $STR1", outFmt),
			},
			repairErr: `unknown name "items"`,
			maskedSOS: []string{
				"read $STR0 as csv called rows",
				fmt.Sprintf("keep rows where %s > $NUM0", col),
				fmt.Sprintf("save rows as %s in $STR1", outFmt),
			},
		}
	}
}
