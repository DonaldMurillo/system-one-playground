package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/DonaldMurillo/system-one-playground/sos"
)

const daemonUsage = `usage: sos daemon <subcommand> [flags]

subcommands:
  add FILE [--id NAME] [--cron EXPR] [--dir DIR]   register a local watcher or scheduled script
  list [--dir DIR] [--json]                        list registered daemon jobs
  remove ID [--dir DIR]                            unregister a daemon job
  run-once [--dir DIR] [--json]                    run one deterministic tick of due jobs
  start [--interval 30s] [--dir DIR]               start the local background daemon loop
  history [--limit 20] [--dir DIR] [--json]        show recent job execution history
  alerts [--limit 20] [--dir DIR] [--json]         show recent local failure alerts
`

func cmdDaemon(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(stdout, daemonUsage)
		return 0
	}
	sub, rest := args[0], args[1:]
	dir := ""
	asJSON := false
	id := ""
	cronExpr := ""
	intervalStr := "30s"
	limit := 20
	var pos []string

	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case "--json":
			asJSON = true
		case "--dir":
			if i+1 >= len(rest) {
				fmt.Fprintln(stderr, "sos: daemon: --dir requires a value")
				return 2
			}
			i++
			dir = rest[i]
		case "--id":
			if i+1 >= len(rest) {
				fmt.Fprintln(stderr, "sos: daemon: --id requires a value")
				return 2
			}
			i++
			id = rest[i]
		case "--cron":
			if i+1 >= len(rest) {
				fmt.Fprintln(stderr, "sos: daemon: --cron requires a value")
				return 2
			}
			i++
			cronExpr = rest[i]
		case "--interval":
			if i+1 >= len(rest) {
				fmt.Fprintln(stderr, "sos: daemon: --interval requires a value")
				return 2
			}
			i++
			intervalStr = rest[i]
		case "--limit":
			if i+1 >= len(rest) {
				fmt.Fprintln(stderr, "sos: daemon: --limit requires a value")
				return 2
			}
			i++
			n, err := strconv.Atoi(rest[i])
			if err != nil || n < 1 {
				fmt.Fprintf(stderr, "sos: daemon: invalid --limit %q\n", rest[i])
				return 2
			}
			limit = n
		default:
			if strings.HasPrefix(rest[i], "-") {
				fmt.Fprintf(stderr, "sos: daemon: unknown flag %s\n", rest[i])
				return 2
			}
			pos = append(pos, rest[i])
		}
	}
	if dir == "" {
		dir, _ = os.Getwd()
	}

	writeOutJSON := func(v any) int {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(v)
		return 0
	}

	switch sub {
	case "add":
		if len(pos) != 1 {
			fmt.Fprintln(stderr, "usage: sos daemon add FILE [--id NAME] [--cron EXPR] [--dir DIR]")
			return 2
		}
		job, err := sos.AddDaemonJob(dir, sos.DaemonJob{
			ID:      id,
			Script:  pos[0],
			Cron:    cronExpr,
			Enabled: true,
		})
		if err != nil {
			fmt.Fprintf(stderr, "sos: daemon add: %v\n", err)
			return 1
		}
		if asJSON {
			return writeOutJSON(job)
		}
		fmt.Fprintf(stdout, "Registered daemon job %q (%s%s) -> %s\n", job.ID, job.Kind, cronLabel(job.Cron), job.Script)
		return 0

	case "list":
		jobs, err := sos.ListDaemonJobs(dir)
		if err != nil {
			fmt.Fprintf(stderr, "sos: daemon list: %v\n", err)
			return 1
		}
		if asJSON {
			return writeOutJSON(jobs)
		}
		if len(jobs) == 0 {
			fmt.Fprintln(stdout, "No daemon jobs registered.")
			return 0
		}
		for _, j := range jobs {
			status := j.LastStatus
			if status == "" {
				status = "pending"
			}
			fmt.Fprintf(stdout, "%-16s  %-6s  %-15s  %-7s  %s\n", j.ID, j.Kind, j.Cron, status, j.Script)
		}
		return 0

	case "remove":
		if len(pos) != 1 {
			fmt.Fprintln(stderr, "usage: sos daemon remove ID [--dir DIR]")
			return 2
		}
		if err := sos.RemoveDaemonJob(dir, pos[0]); err != nil {
			fmt.Fprintf(stderr, "sos: daemon remove: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "Removed daemon job %q\n", pos[0])
		return 0

	case "run-once":
		ctx, cancel := commandSignalContext(context.Background())
		defer cancel()
		runner := sos.NewDaemonRunner(dir)
		recs, err := runner.Tick(ctx, time.Now())
		if err != nil {
			fmt.Fprintf(stderr, "sos: daemon run-once: %v\n", err)
			return 1
		}
		if asJSON {
			return writeOutJSON(recs)
		}
		fmt.Fprintf(stdout, "Ran %d daemon job(s)\n", len(recs))
		for _, r := range recs {
			fmt.Fprintf(stdout, "  %-16s  %-5s  %dms  %s\n", r.JobID, r.Status, r.DurationMs, r.Summary+r.Error)
		}
		return 0

	case "start":
		interval, err := time.ParseDuration(intervalStr)
		if err != nil || interval <= 0 {
			fmt.Fprintf(stderr, "sos: daemon start: invalid --interval %q\n", intervalStr)
			return 2
		}
		ctx, cancel := commandSignalContext(nil)
		defer cancel()
		fmt.Fprintf(stdout, "SysOneScript local daemon started (dir=%s, interval=%s). Press Ctrl+C to stop.\n", dir, interval)
		if err := sos.NewDaemonRunner(dir).Run(ctx, interval); err != nil {
			fmt.Fprintf(stderr, "sos: daemon start: %v\n", err)
			return 1
		}
		return 0

	case "history":
		hist, err := sos.ListDaemonHistory(dir, limit)
		if err != nil {
			fmt.Fprintf(stderr, "sos: daemon history: %v\n", err)
			return 1
		}
		if asJSON {
			return writeOutJSON(hist)
		}
		if len(hist) == 0 {
			fmt.Fprintln(stdout, "No daemon run history yet.")
			return 0
		}
		for _, h := range hist {
			msg := h.Summary
			if h.Error != "" {
				msg = h.Error
			}
			fmt.Fprintf(stdout, "%s  %-16s  %-5s  %4dms  %s\n", h.StartedAt, h.JobID, h.Status, h.DurationMs, msg)
		}
		return 0

	case "alerts":
		alerts, err := sos.ListDaemonAlerts(dir, limit)
		if err != nil {
			fmt.Fprintf(stderr, "sos: daemon alerts: %v\n", err)
			return 1
		}
		if asJSON {
			return writeOutJSON(alerts)
		}
		if len(alerts) == 0 {
			fmt.Fprintln(stdout, "No daemon failure alerts.")
			return 0
		}
		for _, a := range alerts {
			fmt.Fprintf(stdout, "%s  [%-5s]  %-16s  %s\n", a.Timestamp, a.Severity, a.JobID, a.Message)
		}
		return 0

	default:
		fmt.Fprintf(stderr, "sos: daemon: unknown subcommand %q\n", sub)
		fmt.Fprint(stderr, daemonUsage)
		return 2
	}
}

func cronLabel(expr string) string {
	if strings.TrimSpace(expr) == "" {
		return ""
	}
	return " " + expr
}
