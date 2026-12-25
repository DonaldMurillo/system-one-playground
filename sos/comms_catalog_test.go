package sos

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

func TestWave20MBOXAndAttachmentExtraction(t *testing.T) {
	dir := t.TempDir()
	csvPayload := "vendor,amount\nAcme,1250.00\nBeta,480.00\n"
	b64CSV := base64.StdEncoding.EncodeToString([]byte(csvPayload))

	mbox := strings.Join([]string{
		"From ops@northstar.io Thu Dec 24 09:00:00 2026",
		"From: Ops <ops@northstar.io>",
		"To: finance@company.test",
		"Subject: Urgent Q4 Invoice Batch",
		"Date: Thu, 24 Dec 2026 09:00:00 +0000",
		`Content-Type: multipart/mixed; boundary="b1"`,
		"",
		"--b1",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Please process attached Q4 invoices.",
		"--b1",
		`Content-Type: text/csv; name="q4_batch.csv"`,
		"Content-Transfer-Encoding: base64",
		`Content-Disposition: attachment; filename="q4_batch.csv"`,
		"",
		b64CSV,
		"--b1--",
		"",
		"From hr@northstar.io Thu Dec 24 10:15:00 2026",
		"From: HR <hr@northstar.io>",
		"To: all@company.test",
		"Subject: Holiday office hours",
		"Date: Thu, 24 Dec 2026 10:15:00 +0000",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Office closes at 3pm Friday.",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(dir, "inbox.mbox"), []byte(mbox), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Canonical read mbox + extract attachments
	src := strings.Join([]string{
		`read "inbox.mbox" as mbox called emails`,
		`extract attachments from "inbox.mbox" into "attachments" called extracted`,
		`read all csv files in "attachments" called att_rows`,
		`save emails as json in "emails.json"`,
		`save att_rows as csv in "combined_att.csv"`,
	}, "\n") + "\n"
	prog, diags := LoadProgram(filepath.Join(dir, "mbox_test.sos"), src)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram failed: %+v", diags)
	}
	res, err := Run(context.Background(), prog, Options{Dir: dir, Explain: true})
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	if len(res.ExplainSteps) < 4 {
		t.Fatalf("expected explain steps, got %+v", res.ExplainSteps)
	}
	rawEmails, err := os.ReadFile(filepath.Join(dir, "emails.json"))
	if err != nil {
		t.Fatal(err)
	}
	var parsedEmails []map[string]any
	if err := json.Unmarshal(rawEmails, &parsedEmails); err != nil || len(parsedEmails) != 2 {
		t.Fatalf("expected 2 emails, got %d (%v): %s", len(parsedEmails), err, string(rawEmails))
	}
	if _, err := os.Stat(filepath.Join(dir, "attachments", "q4_batch.csv")); err != nil {
		t.Fatalf("expected extracted attachment q4_batch.csv: %v", err)
	}
	recs := readCSVRecords(t, filepath.Join(dir, "combined_att.csv"))
	if len(recs) != 3 {
		t.Fatalf("expected header + 2 rows from extracted CSV, got %+v", recs)
	}

	// 2. English attachment extraction lowering
	prompt := `Extract all attachments from inbox.mbox into ./pulled and combine all CSV files into pulled_rows.csv.`
	an, err := Analyze(context.Background(), prompt, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("English attachment Analyze failed: %v", err)
	}
	if !strings.Contains(an.Canonical, `extract attachments from "inbox.mbox" into "./pulled"`) {
		t.Fatalf("unexpected canonical:\n%s", an.Canonical)
	}
	p2, d2 := LoadProgram(filepath.Join(dir, "eng_att.sos"), an.Canonical)
	if p2 == nil || len(d2) > 0 {
		t.Fatalf("LoadProgram English failed: %+v\n%s", d2, an.Canonical)
	}
	if _, err := Run(context.Background(), p2, Options{Dir: dir}); err != nil {
		t.Fatalf("Run English attachment failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "pulled_rows.csv")); err != nil {
		t.Fatalf("expected pulled_rows.csv: %v", err)
	}
}

func TestWave20ICSCalendarReadFilterAndWrite(t *testing.T) {
	dir := t.TempDir()
	ics := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:evt-1@acme.test",
		"DTSTART:20260410T140000Z",
		"DTEND:20260410T153000Z",
		"SUMMARY:Q2 Budget Review",
		"LOCATION:Conf Room A",
		"ORGANIZER:mailto:cfo@acme.test",
		"STATUS:CONFIRMED",
		"END:VEVENT",
		"BEGIN:VEVENT",
		"UID:evt-2@acme.test",
		"DTSTART:20260411T090000Z",
		"DTEND:20260411T091500Z",
		"SUMMARY:Daily Standup",
		"LOCATION:Zoom",
		"ORGANIZER:mailto:eng@acme.test",
		"STATUS:CONFIRMED",
		"END:VEVENT",
		"BEGIN:VEVENT",
		"UID:evt-3@acme.test",
		"DTSTART:20260412T160000Z",
		"DTEND:20260412T170000Z",
		"SUMMARY:Vendor Security Audit",
		"LOCATION:Room B",
		"ORGANIZER:mailto:sec@acme.test",
		"STATUS:CONFIRMED",
		"END:VEVENT",
		"END:VCALENDAR",
		"",
	}, "\r\n")
	if err := os.WriteFile(filepath.Join(dir, "team_calendar.ics"), []byte(ics), 0o644); err != nil {
		t.Fatal(err)
	}

	prompt := `Read team_calendar.ics, keep only meetings where duration_minutes is greater than 30, sort them by duration_minutes descending, and save the filtered meetings to long_meetings.ics.`
	an, err := Analyze(context.Background(), prompt, AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    dir,
	})
	if err != nil {
		t.Fatalf("Analyze ICS failed: %v", err)
	}
	prog, diags := LoadProgram(filepath.Join(dir, "ics.sos"), an.Canonical)
	if prog == nil || len(diags) > 0 {
		t.Fatalf("LoadProgram ICS failed: %+v\ncanonical:\n%s", diags, an.Canonical)
	}
	if _, err := Run(context.Background(), prog, Options{Dir: dir}); err != nil {
		t.Fatalf("Run ICS failed: %v\ncanonical:\n%s", err, an.Canonical)
	}
	outBytes, err := os.ReadFile(filepath.Join(dir, "long_meetings.ics"))
	if err != nil {
		t.Fatal(err)
	}
	events, err := decodeICS(outBytes)
	if err != nil {
		t.Fatalf("decodeICS output failed: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("expected 2 meetings > 30 mins, got %d: %+v\ncanonical:\n%s", len(events), events, an.Canonical)
	}
	first := events[0].(map[string]any)
	if first["summary"] != "Q2 Budget Review" || first["duration_minutes"] != float64(90) {
		t.Fatalf("expected Q2 Budget Review (90m) first, got %+v", first)
	}
}

func TestWave20LocalTableCatalogUpsertAndQuery(t *testing.T) {
	dir := t.TempDir()
	batch1 := "vendor_id,name,tier,spend\nV1,Acme Supply,Gold,4500\nV2,Beacon Logistics,Silver,1800\n"
	batch2 := "vendor_id,name,tier,spend\nV2,Beacon Logistics,Gold,3200\nV3,Crestline Tech,Bronze,950\n"
	_ = os.WriteFile(filepath.Join(dir, "vendors_jan.csv"), []byte(batch1), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "vendors_feb.csv"), []byte(batch2), 0o644)

	// Run 1: English store into local catalog keyed by vendor_id
	p1 := `Read vendors_jan.csv and upsert it into the local catalog table vendors keyed by vendor_id.`
	if _, _, err := runRound7English(t, dir, p1); err != nil {
		t.Fatalf("Catalog run 1 failed: %v", err)
	}
	// Run 2: English upsert second batch (updates V2, inserts V3)
	p2 := `Read vendors_feb.csv and upsert it into the local catalog table vendors keyed by vendor_id.`
	if _, _, err := runRound7English(t, dir, p2); err != nil {
		t.Fatalf("Catalog run 2 failed: %v", err)
	}

	tables, err := ListCatalogTables(dir)
	if err != nil || len(tables) != 1 || tables[0].RowCount != 3 {
		t.Fatalf("expected 1 catalog table with 3 upserted rows, got %+v (%v)", tables, err)
	}

	// Run 3: English load from catalog, filter Gold tier, sort descending by spend, save CSV
	p3 := `Load the vendors table from the local catalog, keep rows where tier is Gold, sort by spend descending, and save to gold_vendors.csv.`
	canon3, _, err := runRound7English(t, dir, p3)
	if err != nil {
		t.Fatalf("Catalog load failed: %v\ncanonical:\n%s", err, canon3)
	}
	recs := readCSVRecords(t, filepath.Join(dir, "gold_vendors.csv"))
	if len(recs) != 3 || !strings.Contains(strings.Join(recs[1], ","), "V1") || !strings.Contains(strings.Join(recs[2], ","), "3200") {
		t.Fatalf("expected V1 (4500) then V2 (3200), got %+v\ncanonical:\n%s", recs, canon3)
	}
}
