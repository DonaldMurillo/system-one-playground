package main

import (
	"fmt"
	"math/rand"
	"strings"
)

// genV8OfficeControlOpenAPI generates diverse, sos.Check-verified v8 training
// examples covering Waves 1-6 office formats/primitives, Phase A control flow
// (fan-out, conditional branching, bounded retry/otherwise), and Phase B
// OpenAPI connector workflows.
func genV8OfficeControlOpenAPI(rng *rand.Rand) rawExample {
	switch rng.Intn(16) {
	case 0: // Folder batching + filter + Excel/Word/PDF/HTML/CSV export
		folder := pick(rng, []string{"monthly", "invoices", "exports", "quarterly", "incoming", "batch_data", "reports_in"})
		srcFmt := pick(rng, []string{"csv", "json", "xlsx"})
		outFmt := pick(rng, []string{"xlsx", "docx", "pdf", "html", "csv", "json"})
		outFile := fmt.Sprintf("%s_filtered.%s", pick(rng, []string{"high_value", "qualified", "flagged", "summary", "output"}), outFmt)
		field := pick(rng, []string{"amount", "total", "price", "cost", "revenue", "score"})
		opWord, opSym := pickCmpOp(rng)
		thresh := pick(rng, []int{50, 100, 250, 500, 750, 1000, 2500})
		col := pick(rng, []string{"batch_rows", "combined_rows", "records", "all_rows"})
		tmpl := pick(rng, []string{
			"Combine all %s files in the %s folder, keep only rows where %s %s %d, and save to %s.",
			"Read every %s file in %s, filter where %s %s %d, and export the results to %s.",
			"Batch load all %s files from %s, keep entries with %s %s %d, and write %s.",
			"Merge every %s inside %s, filter rows having %s %s %d, and save as %s.",
			"Load all %s files located in %s, drop rows unless %s %s %d, and output to %s.",
		})
		return rawExample{
			tier: "v8_office", category: "v8_folder_batch_export",
			english: fmt.Sprintf(tmpl, srcFmt, quoteLit(rng, folder), field, opWord, thresh, quoteOrBareFile(rng, outFile)),
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("read all %s files in $STR0 called %s", srcFmt, col),
				fmt.Sprintf("keep %s where %s %s $NUM0", col, field, opSym),
				fmt.Sprintf("save %s as %s in $STR1", col, outFmt),
			},
		}

	case 1: // Pivot table to Excel, HTML, CSV, or DOCX
		src := pick(rng, []string{"expenses.csv", "sales.csv", "spend.xlsx", "budget.csv", "orders.xlsx", "ledger.csv"})
		srcFmt := "csv"
		if strings.HasSuffix(src, ".xlsx") {
			srcFmt = "xlsx"
		}
		outFmt := pick(rng, []string{"xlsx", "html", "docx", "csv"})
		outFile := fmt.Sprintf("%s.%s", pick(rng, []string{"pivot_summary", "quarterly_pivot", "dept_matrix", "rollup_pivot"}), outFmt)
		rowF := pick(rng, []string{"department", "region", "owner", "category", "team"})
		colF := pick(rng, []string{"quarter", "status", "month", "tier", "channel"})
		valF := pick(rng, []string{"amount", "total", "revenue", "cost"})
		aggMode := pick(rng, []string{"summing", "averaging"})
		aggWord := "summing"
		if aggMode == "averaging" {
			aggWord = pick(rng, []string{"averaging", "computing the average of"})
		} else {
			aggWord = pick(rng, []string{"summing", "totaling", "adding up"})
		}
		tmpl := pick(rng, []string{
			"Read %s and create a pivot table with %s as rows and %s as columns, %s %s. Save it to %s.",
			"Load %s, pivot by %s across %s %s %s, and save to %s.",
			"Open %s, build a cross-tab pivot of %s rows by %s columns %s %s, and export to %s.",
			"Pivot %s with %s as row labels and %s as column headers %s %s, then write %s.",
		})
		return rawExample{
			tier: "v8_office", category: "v8_pivot_table",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), rowF, colF, aggWord, valF, quoteOrBareFile(rng, outFile)),
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("read $STR0 as %s called records", srcFmt),
				fmt.Sprintf("pivot records by %s across %s %s %s called pivot_table", rowF, colF, aggMode, valF),
				fmt.Sprintf("save pivot_table as %s in $STR1", outFmt),
			},
		}

	case 2: // Structured diff to JSON or HTML
		pair := pick(rng, [][2]string{
			{"old_prices.csv", "new_prices.csv"},
			{"catalog_v1.csv", "catalog_v2.csv"},
			{"baseline.json", "current.json"},
			{"yesterday.csv", "today.csv"},
			{"q1_roster.csv", "q2_roster.csv"},
			{"prev_inventory.xlsx", "curr_inventory.xlsx"},
		})
		left, right := pair[0], pair[1]
		leftFmt, rightFmt := inferV8Fmt(left), inferV8Fmt(right)
		keyF := pick(rng, []string{"sku", "id", "email", "code", "account_id"})
		outFmt := pick(rng, []string{"json", "html"})
		outFile := fmt.Sprintf("%s.%s", pick(rng, []string{"price_diff", "changes", "delta_report", "diff_summary"}), outFmt)
		tmpl := pick(rng, []string{
			"Compare %s against %s by %s to find added, removed, and modified entries, and save the diff to %s.",
			"Diff %s against %s on %s and write the structured diff to %s.",
			"Find what was added, removed, or changed between %s and %s using %s and export to %s.",
			"Run a structured comparison of %s vs %s keyed on %s and save to %s.",
		})
		return rawExample{
			tier: "v8_office", category: "v8_structured_diff",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, left), quoteOrBareFile(rng, right), keyF, quoteOrBareFile(rng, outFile)),
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("read $STR0 as %s called left_rows", leftFmt),
				fmt.Sprintf("read $STR1 as %s called right_rows", rightFmt),
				fmt.Sprintf("diff left_rows against right_rows on %s called diff_result", keyF),
				fmt.Sprintf("save diff_result as %s in $STR2", outFmt),
			},
		}

	case 3: // Explicit inner/left/anti join
		mode := pick(rng, []string{"inner", "left", "anti"})
		left := pick(rng, []string{"invoices.csv", "orders.csv", "employees.csv", "accounts.csv"})
		right := pick(rng, []string{"payments.json", "customers.csv", "departments.json", "shipments.csv"})
		keyF := pick(rng, []string{"id", "invoice_id", "customer_id", "sku", "email"})
		outFmt := pick(rng, []string{"csv", "xlsx", "json"})
		outFile := fmt.Sprintf("%s_%s.%s", mode, pick(rng, []string{"joined", "result", "reconciled", "matched"}), outFmt)
		var tmpl string
		switch mode {
		case "anti":
			tmpl = pick(rng, []string{
				"Find all records in %s whose %s does not exist in %s and save to %s.",
				"Anti join %s with %s on %s and export unmatched rows to %s.",
				"Export rows from %s that have no matching %s in %s to %s.",
			})
		case "left":
			tmpl = pick(rng, []string{
				"Left join %s with %s on %s and save to %s.",
				"Keep all rows from %s enriched with matching %s on %s and save to %s.",
				"Combine every record in %s with optional details from %s using %s and write %s.",
			})
		default:
			tmpl = pick(rng, []string{
				"Inner join %s with %s on %s and save matching rows to %s.",
				"Join %s and %s on %s keeping only matching records and save to %s.",
				"Match rows present in both %s and %s by %s and export to %s.",
			})
		}
		eng := ""
		if strings.Contains(tmpl, "whose %s") || strings.Contains(tmpl, "matching %s in") {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, left), keyF, quoteOrBareFile(rng, right), quoteOrBareFile(rng, outFile))
		} else {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, left), quoteOrBareFile(rng, right), keyF, quoteOrBareFile(rng, outFile))
		}
		return rawExample{
			tier: "v8_office", category: "v8_explicit_join",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("read $STR0 as %s called left_tbl", inferV8Fmt(left)),
				fmt.Sprintf("read $STR1 as %s called right_tbl", inferV8Fmt(right)),
				fmt.Sprintf("%s join left_tbl with right_tbl on %s called joined_rows", mode, keyF),
				fmt.Sprintf("save joined_rows as %s in $STR2", outFmt),
			},
		}

	case 4: // Inline SVG chart (bar/line/pie) to HTML
		chartKind := pick(rng, []string{"bar", "line", "pie"})
		src := pick(rng, []string{"summary.csv", "monthly_totals.csv", "revenue_by_dept.xlsx", "metrics.json"})
		xF := pick(rng, []string{"dept", "department", "region", "month", "category", "quarter"})
		yF := pick(rng, []string{"total", "amount", "revenue", "count", "spend"})
		outFile := fmt.Sprintf("%s_%s_chart.html", xF, chartKind)
		tmpl := pick(rng, []string{
			"Read %s and create a %s chart showing %s by %s. Save the chart to %s.",
			"Load %s, render a %s chart of %s per %s, and save it to %s.",
			"Plot a %s chart from %s with %s grouped by %s and write %s.",
			"Open %s, generate an SVG %s chart for %s by %s, and export to %s.",
		})
		eng := ""
		if strings.HasPrefix(tmpl, "Plot") {
			eng = fmt.Sprintf(tmpl, chartKind, quoteOrBareFile(rng, src), yF, xF, quoteOrBareFile(rng, outFile))
		} else {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), chartKind, yF, xF, quoteOrBareFile(rng, outFile))
		}
		return rawExample{
			tier: "v8_office", category: "v8_svg_chart",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("read $STR0 as %s called chart_data", inferV8Fmt(src)),
				fmt.Sprintf("chart chart_data by %s value %s as %s called chart_svg", xF, yF, chartKind),
				"save chart_svg as html in $STR1",
			},
		}

	case 5: // Computed column + date aging filter
		src := pick(rng, []string{"items.csv", "invoices.csv", "products.csv", "contracts.xlsx"})
		outFmt := pick(rng, []string{"csv", "xlsx", "json", "html"})
		outFile := fmt.Sprintf("%s.%s", pick(rng, []string{"overdue_margins", "overdue_items", "aged_records", "computed_export"}), outFmt)
		exprCase := rng.Intn(3)
		var colName, exprEng, exprSOS string
		switch exprCase {
		case 0:
			colName, exprEng, exprSOS = "margin", "price minus cost", "price - cost"
		case 1:
			colName, exprEng, exprSOS = "net_total", "subtotal plus tax", "subtotal + tax"
		default:
			colName, exprEng, exprSOS = "line_total", "quantity times unit_price", "quantity * unit_price"
		}
		dateF := pick(rng, []string{"due_date", "expiry_date", "target_date"})
		dateCondEng, dateCondSOS := pickDateCond(rng, dateF)
		tmpl := pick(rng, []string{
			"Read %s, add a computed %s column equal to %s, keep only rows where %s, and save to %s.",
			"Load %s, add column %s as %s, filter rows where %s, and export to %s.",
			"Open %s, compute %s = %s for every row, keep records with %s, and write %s.",
		})
		return rawExample{
			tier: "v8_office", category: "v8_computed_col_date_filter",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), colName, exprEng, dateCondEng, quoteOrBareFile(rng, outFile)),
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("read $STR0 as %s called records", inferV8Fmt(src)),
				fmt.Sprintf("add column %s to records as %s", colName, exprSOS),
				fmt.Sprintf("keep records where %s", dateCondSOS),
				fmt.Sprintf("save records as %s in $STR1", outFmt),
			},
		}

	case 6: // PDF/DOCX reading + regex extraction
		src := pick(rng, []string{"invoice.pdf", "contract.docx", "statement.pdf", "memo.docx", "vendor_pack.pdf", "agreement.docx"})
		srcFmt := inferV8Fmt(src)
		pat := pick(rng, []string{"INV-[0-9]{4}-[0-9]{3}", "PO-[0-9]{5}", "ORD-[0-9]{6}", "[A-Z]{2}-[0-9]{4}", "ACCT-[0-9]{4}"})
		tmpl := pick(rng, []string{
			"Read %s, extract all matches of %q, and print them.",
			"Open %s, pull out every %q pattern, and show the matches.",
			"Parse %s, find all strings matching %q, and print them to the console.",
			"Load %s, run regex extraction for %q, and display the results.",
		})
		return rawExample{
			tier: "v8_office", category: "v8_doc_regex_extract",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), pat),
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("read $STR0 as %s called doc_text", srcFmt),
				"extract $STR1 from doc_text called matches",
				"show matches",
			},
		}

	case 7: // EML inbox parsing to JSON/CSV/XLSX
		folder := pick(rng, []string{"inbox", "mail_archive", "support_mail", "incoming_emails", "correspondence"})
		outFmt := pick(rng, []string{"json", "csv", "xlsx"})
		outFile := fmt.Sprintf("%s.%s", pick(rng, []string{"emails", "inbox_parsed", "messages", "mail_export"}), outFmt)
		tmpl := pick(rng, []string{
			"Read all .eml files in the %s folder and save the parsed emails to %s.",
			"Load every eml message from %s and export them to %s.",
			"Parse all email files inside %s and save the structured list to %s.",
			"Collect all .eml files in %s and write them to %s.",
		})
		return rawExample{
			tier: "v8_office", category: "v8_eml_batch",
			english: fmt.Sprintf(tmpl, quoteLit(rng, folder), quoteOrBareFile(rng, outFile)),
			kind:    "lower",
			maskedSOS: []string{
				"read all eml files in $STR0 called emails",
				fmt.Sprintf("save emails as %s in $STR1", outFmt),
			},
		}

	case 8: // Zip and Unzip archive ops
		if rng.Intn(2) == 0 {
			folder := pick(rng, []string{"reports", "exports", "deliverables", "invoices", "docs", "audit_pack"})
			zipFile := fmt.Sprintf("%s_%s.zip", folder, pick(rng, []string{"bundle", "archive", "pack", "backup"}))
			tmpl := pick(rng, []string{
				"Zip the %s folder into %s.",
				"Archive %s into %s.",
				"Compress the %s directory into a zip file at %s.",
				"Bundle everything in %s into %s.",
			})
			return rawExample{
				tier: "v8_office", category: "v8_zip_archive",
				english:   fmt.Sprintf(tmpl, quoteLit(rng, folder), quoteOrBareFile(rng, zipFile)),
				kind:      "lower",
				maskedSOS: []string{"zip $STR0 into $STR1"},
			}
		}
		zipFile := pick(rng, []string{"incoming.zip", "archive.zip", "vendor_drop.zip", "monthly_pack.zip"})
		destDir := pick(rng, []string{"unpacked", "staging", "extracted", "workspace_in"})
		tmpl := pick(rng, []string{
			"Unzip %s into the %s folder.",
			"Extract %s into %s.",
			"Unpack zip archive %s to directory %s.",
		})
		return rawExample{
			tier: "v8_office", category: "v8_unzip_archive",
			english:   fmt.Sprintf(tmpl, quoteOrBareFile(rng, zipFile), quoteLit(rng, destDir)),
			kind:      "lower",
			maskedSOS: []string{"unzip $STR0 into $STR1"},
		}

	case 9: // Persistent KV store
		key := pick(rng, []string{"last_sync", "watermark", "last_batch_id", "cursor", "last_export_date", "run_state"})
		val := pick(rng, []string{"2026-12-24", "batch_42", "completed", "ok", "v2", "0"})
		store := pick(rng, []string{"state.json", "kv_store.json", "checkpoint.json", "tracker.json"})
		if rng.Intn(2) == 0 {
			tmpl := pick(rng, []string{
				"Store %q as %q in %s.",
				"Save key %q with value %q in the persistent store %s.",
				"Persist %q = %q into %s.",
			})
			return rawExample{
				tier: "v8_office", category: "v8_kv_store",
				english:   fmt.Sprintf(tmpl, key, val, quoteOrBareFile(rng, store)),
				kind:      "lower",
				maskedSOS: []string{"store $STR0 as $STR1 in $STR2"},
			}
		}
		tmpl := pick(rng, []string{
			"Load %q from %s defaulting to %q and print it.",
			"Read saved key %q from %s (fallback %q) and show it.",
			"Fetch %q from state store %s with default %q and display the value.",
		})
		return rawExample{
			tier: "v8_office", category: "v8_kv_load",
			english: fmt.Sprintf(tmpl, key, quoteOrBareFile(rng, store), val),
			kind:    "lower",
			maskedSOS: []string{
				"load $STR0 from $STR1 default $STR2 called stored_val",
				"show stored_val",
			},
		}

	case 10: // Offline zero-token Local System One classify & judge
		if rng.Intn(2) == 0 {
			src := pick(rng, []string{"tickets.csv", "inbox.csv", "feedback.csv", "requests.csv", "leads.csv"})
			outFmt := pick(rng, []string{"xlsx", "csv", "json", "html"})
			outFile := fmt.Sprintf("%s.%s", pick(rng, []string{"ticket_urgency", "triaged", "classified", "labeled_rows"}), outFmt)
			colName := pick(rng, []string{"urgency", "priority", "risk", "tier"})
			tmpl := pick(rng, []string{
				"Read %s and classify each row's %s as critical, high, or normal locally. Save to %s.",
				"Load %s, label each item's %s as critical, high, or normal offline, and export to %s.",
				"Open %s, use local System One to categorize %s as critical, high, or normal, and write %s.",
			})
			return rawExample{
				tier: "v8_local_s1", category: "v8_local_classify",
				english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), colName, quoteOrBareFile(rng, outFile)),
				kind:    "lower",
				maskedSOS: []string{
					"read $STR0 as csv called rows",
					"for each row in rows:",
					fmt.Sprintf(`  classify row by jev "Classify %s" called local_cls:`, colName),
					`    model "local"`,
					`    "critical": "critical outage urgent emergency"`,
					`    "high": "high priority escalation"`,
					`    "normal": "normal routine inquiry"`,
					fmt.Sprintf("  set %s of row to local_cls.value", colName),
					fmt.Sprintf("save rows as %s in $STR1", outFmt),
				},
			}
		}
		src := pick(rng, []string{"meeting_notes.txt", "contract.docx", "memo.txt", "policy.pdf", "email.txt"})
		srcFmt := inferV8Fmt(src)
		outFile := pick(rng, []string{"check.json", "judgment.json", "review.json", "compliance_check.json"})
		q := pick(rng, []string{
			"it contains leadership action items",
			"it requires legal approval",
			"it mentions a production incident",
			"it contains budget sign-off",
		})
		tmpl := pick(rng, []string{
			"Read %s and judge locally whether %s, saving the result to %s.",
			"Load %s, evaluate offline if %s, and write the judgment to %s.",
			"Open %s and use local System One to check whether %s, exporting to %s.",
		})
		return rawExample{
			tier: "v8_local_s1", category: "v8_local_judge",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), q, quoteOrBareFile(rng, outFile)),
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf("read $STR0 as %s called doc_content", srcFmt),
				fmt.Sprintf(`judge doc_content by jev "Does this content satisfy: %s?" called local_judgment:`, q),
				`  model "local"`,
				"save local_judgment as json in $STR1",
			},
		}

	case 11: // Phase A: Per-entity template mail-merge fan-out
		src := pick(rng, []string{"invoices.csv", "customers.csv", "members.csv", "vendors.csv", "orders.csv"})
		entity := pick(rng, []string{"client", "customer", "vendor", "member", "account"})
		outFmt := pick(rng, []string{"pdf", "html", "docx", "txt"})
		tpl := pick(rng, []string{"invoice_template.html", "notice_template.txt", "welcome_letter.html", "summary_tpl.md"})
		outDir := pick(rng, []string{"reports", "out", "letters", "statements", "drafts"})
		tmpl := pick(rng, []string{
			"For each %s in %s, render %s and save to %s/{%s}.%s.",
			"Read %s and for each %s render template %s saving to %s/{%s}.%s.",
			"Mail-merge %s using template %s for each %s into %s/{%s}.%s.",
		})
		var eng string
		if strings.HasPrefix(tmpl, "For each") {
			eng = fmt.Sprintf(tmpl, entity, quoteOrBareFile(rng, src), quoteOrBareFile(rng, tpl), outDir, entity, outFmt)
		} else if strings.HasPrefix(tmpl, "Read") {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), entity, quoteOrBareFile(rng, tpl), outDir, entity, outFmt)
		} else {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), quoteOrBareFile(rng, tpl), entity, outDir, entity, outFmt)
		}
		sosFmt := outFmt
		if sosFmt == "txt" {
			sosFmt = "text"
		}
		return rawExample{
			tier: "v8_control_flow", category: "v8_fanout_template",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called records",
				"for each row in records:",
				"  render template $STR1 with row called rendered_doc",
				fmt.Sprintf(`  save rendered_doc as %s in "%s/{row.%s}.%s"`, sosFmt, outDir, entity, outFmt),
			},
		}

	case 12: // Phase A: Per-group report fan-out
		src := pick(rng, []string{"expenses.csv", "sales.csv", "tickets.csv", "payroll.csv", "inventory.csv"})
		outFmt := pick(rng, []string{"docx", "pdf", "csv", "html", "xlsx"})
		field := pick(rng, []string{"department", "region", "owner", "category", "team"})
		outDir := pick(rng, []string{"dept_reports", "by_group", "splits", "reports"})
		tmpl := pick(rng, []string{
			"For each %s in %s, save a %s report to %s/{%s}.%s.",
			"Split %s by %s and write a separate %s file to %s/{%s}.%s.",
			"Group %s by %s and export each group as %s to %s/{%s}.%s.",
		})
		var eng string
		if strings.HasPrefix(tmpl, "For each") {
			eng = fmt.Sprintf(tmpl, field, quoteOrBareFile(rng, src), outFmt, outDir, field, outFmt)
		} else {
			eng = fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), field, outFmt, outDir, field, outFmt)
		}
		return rawExample{
			tier: "v8_control_flow", category: "v8_fanout_group",
			english: eng,
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called records",
				fmt.Sprintf("group records by %s called records_by_%s", field, field),
				fmt.Sprintf("for each grp in records_by_%s:", field),
				fmt.Sprintf(`  save grp.items as %s in "%s/{grp.key}.%s"`, outFmt, outDir, outFmt),
			},
		}

	case 13: // Phase A: Conditional if / otherwise branching
		src := pick(rng, []string{"tickets.csv", "invoices.csv", "expenses.csv", "orders.csv", "alerts.csv"})
		field := pick(rng, []string{"priority", "status", "severity", "stage"})
		val := pick(rng, []string{"high", "critical", "overdue", "failed", "unpaid"})
		outFmt := pick(rng, []string{"docx", "csv", "html", "pdf", "xlsx"})
		outFile := fmt.Sprintf("%s.%s", pick(rng, []string{"escalations", "alerts", "flagged", "urgent_report"}), outFmt)
		elseFile := pick(rng, []string{"status.txt", "summary.txt", "health.txt"})
		elseMsg := pick(rng, []string{"All clear", "No matches found", "Nothing to escalate", "Queue healthy"})
		tmpl := pick(rng, []string{
			"Read %s, keep only rows where %s is %q. If any rows remain, save them to %s; otherwise write %q to %s.",
			"Load %s and filter where %s is %q. If count > 0, export to %s; otherwise save %q to %s.",
			"Open %s, keep records with %s equal to %q. If matches exist, write %s; else write %q to %s.",
		})
		return rawExample{
			tier: "v8_control_flow", category: "v8_if_otherwise",
			english: fmt.Sprintf(tmpl, quoteOrBareFile(rng, src), field, val, quoteOrBareFile(rng, outFile), elseMsg, quoteOrBareFile(rng, elseFile)),
			kind:    "lower",
			maskedSOS: []string{
				"read $STR0 as csv called records",
				fmt.Sprintf("keep records where %s is $STR1", field),
				"when count of records > 0:",
				fmt.Sprintf("  save records as %s in $STR2", outFmt),
				"otherwise:",
				"  save $STR3 as text in $STR4",
			},
		}

	case 14: // Phase A: Bounded retry with otherwise fallback
		attempts := pick(rng, []int{2, 3, 4, 5})
		primary := pick(rng, []string{"primary.csv", "live_feed.csv", "latest.csv", "daily_drop.csv"})
		backup := pick(rng, []string{"backup.csv", "cached.csv", "fallback.csv", "yesterday.csv"})
		outFmt := pick(rng, []string{"json", "csv", "xlsx"})
		outFile := fmt.Sprintf("%s.%s", pick(rng, []string{"result", "recovered", "output", "merged"}), outFmt)
		tmpl := pick(rng, []string{
			"Retry %d times reading %s, otherwise fall back to %s and save to %s.",
			"Retry up to %d times loading %s; otherwise read %s and export to %s.",
			"Attempt %d retries to open %s, else fall back to %s and write %s.",
		})
		return rawExample{
			tier: "v8_control_flow", category: "v8_retry_otherwise",
			english: fmt.Sprintf(tmpl, attempts, quoteOrBareFile(rng, primary), quoteOrBareFile(rng, backup), quoteOrBareFile(rng, outFile)),
			kind:    "lower",
			maskedSOS: []string{
				"make loaded_data empty list",
				"retry $NUM0 times:",
				"  read $STR0 as csv called primary",
				"  assign loaded_data primary",
				"otherwise:",
				"  read $STR1 as csv called backup",
				"  assign loaded_data backup",
				fmt.Sprintf("save loaded_data as %s in $STR2", outFmt),
			},
		}

	default: // Phase B: OpenAPI connector module call + optional filter + export
		conn := pick(rng, []string{"billing", "crm", "helpdesk", "stripe", "jira", "inventory", "payroll"})
		action := pick(rng, []string{"list_invoices", "list_customers", "list_tickets", "list_orders", "list_issues", "list_payments"})
		param := pick(rng, []string{"status", "state", "stage", "tier"})
		val := pick(rng, []string{"open", "active", "unpaid", "pending", "closed", "overdue"})
		outFmt := pick(rng, []string{"csv", "xlsx", "json", "html", "docx"})
		outFile := fmt.Sprintf("%s_%s.%s", conn, val, outFmt)
		actionWords := strings.ReplaceAll(action, "_", " ")
		if rng.Intn(2) == 0 {
			tmpl := pick(rng, []string{
				"Using %s, %s with %s %q and save to %s.",
				"Using the %s connector, call %s where %s is %q and export to %s.",
				"Using %s api, %s with %s=%q and write results to %s.",
			})
			return rawExample{
				tier: "v8_connector", category: "v8_openapi_connector",
				english: fmt.Sprintf(tmpl, conn, actionWords, param, val, quoteOrBareFile(rng, outFile)),
				kind:    "lower",
				maskedSOS: []string{
					fmt.Sprintf(`import "connectors/%s" as %s`, conn, conn),
					fmt.Sprintf("call %s.%s with $STR0 called api_result", conn, action),
					fmt.Sprintf("save api_result as %s in $STR1", outFmt),
				},
			}
		}
		thresh := pick(rng, []int{100, 500, 1000})
		field := pick(rng, []string{"amount", "total", "balance"})
		tmpl := pick(rng, []string{
			"Using %s, %s, keep only rows where %s > %d, and save to %s.",
			"Using the %s connector, fetch %s, filter where %s is greater than %d, and export to %s.",
		})
		return rawExample{
			tier: "v8_connector", category: "v8_openapi_connector_filter",
			english: fmt.Sprintf(tmpl, conn, actionWords, field, thresh, quoteOrBareFile(rng, outFile)),
			kind:    "lower",
			maskedSOS: []string{
				fmt.Sprintf(`import "connectors/%s" as %s`, conn, conn),
				fmt.Sprintf("call %s.%s with null called api_result", conn, action),
				fmt.Sprintf("keep api_result where %s > $NUM0", field),
				fmt.Sprintf("save api_result as %s in $STR0", outFmt),
			},
		}
	}
}

func inferV8Fmt(name string) string {
	low := strings.ToLower(name)
	switch {
	case strings.HasSuffix(low, ".xlsx"):
		return "xlsx"
	case strings.HasSuffix(low, ".json"):
		return "json"
	case strings.HasSuffix(low, ".docx"):
		return "docx"
	case strings.HasSuffix(low, ".pdf"):
		return "pdf"
	case strings.HasSuffix(low, ".txt"):
		return "text"
	default:
		return "csv"
	}
}

func pickCmpOp(rng *rand.Rand) (word, sym string) {
	switch rng.Intn(3) {
	case 0:
		return pick(rng, []string{"is greater than", ">", "exceeds"}), ">"
	case 1:
		return pick(rng, []string{"is at least", ">="}), ">="
	default:
		return pick(rng, []string{"is less than", "<", "is under"}), "<"
	}
}

func pickDateCond(rng *rand.Rand, dateF string) (eng, sosCond string) {
	switch rng.Intn(2) {
	case 0:
		return fmt.Sprintf("%s is before today", dateF), fmt.Sprintf("%s is before today", dateF)
	default:
		return fmt.Sprintf("%s is after today", dateF), fmt.Sprintf("%s is after today", dateF)
	}
}
