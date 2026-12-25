package sos

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/DonaldMurillo/system-one-playground/sosconfig"
)

// DaemonJob defines a registered local background watcher or scheduled job.
type DaemonJob struct {
	ID            string `json:"id"`
	Script        string `json:"script"`
	Kind          string `json:"kind"` // "cron" or "watch"
	Cron          string `json:"cron,omitempty"`
	Enabled       bool   `json:"enabled"`
	CreatedAt     string `json:"createdAt"`
	LastRunAt     string `json:"lastRunAt,omitempty"`
	LastStatus    string `json:"lastStatus,omitempty"`
	LastError     string `json:"lastError,omitempty"`
	LastMinuteKey string `json:"lastMinuteKey,omitempty"`
}

// DaemonRunRecord captures one execution of a DaemonJob persisted in history.jsonl.
type DaemonRunRecord struct {
	JobID      string `json:"jobId"`
	Script     string `json:"script"`
	Kind       string `json:"kind"`
	StartedAt  string `json:"startedAt"`
	DurationMs int64  `json:"durationMs"`
	Status     string `json:"status"` // "ok" or "error"
	Summary    string `json:"summary,omitempty"`
	Error      string `json:"error,omitempty"`
	SnapshotID string `json:"snapshotId,omitempty"`
}

// DaemonAlert records a local failure alert in alerts.jsonl when a daemon job fails.
type DaemonAlert struct {
	Timestamp string `json:"timestamp"`
	JobID     string `json:"jobId"`
	Script    string `json:"script"`
	Severity  string `json:"severity"`
	Message   string `json:"message"`
}

func daemonStateDir(dir string) string {
	if dir == "" {
		dir = "."
	}
	return filepath.Join(dir, ".sos", "daemon")
}

// CronMatches reports whether timestamp t matches the 5-field cron expression.
func CronMatches(expr string, t time.Time) (bool, error) {
	sched, err := parseCronSchedule(strings.TrimSpace(expr))
	if err != nil {
		return false, err
	}
	if !sched.minute.values[t.Minute()] || !sched.hour.values[t.Hour()] || !sched.month.values[int(t.Month())] {
		return false, nil
	}
	domMatch := sched.dom.values[t.Day()]
	dowMatch := sched.dow.values[int(t.Weekday())]
	if sched.dom.restricted && sched.dow.restricted {
		return domMatch || dowMatch, nil
	}
	return domMatch && dowMatch, nil
}

// AddDaemonJob registers or updates a local daemon job in <dir>/.sos/daemon/jobs.json.
// If job.Cron is empty, inspects the script text to infer a plain-English schedule cron
// or defaults to Kind="watch".
func AddDaemonJob(dir string, job DaemonJob) (*DaemonJob, error) {
	if strings.TrimSpace(job.Script) == "" {
		return nil, fmt.Errorf("script path is required")
	}
	if dir == "" {
		dir = "."
	}
	scriptAbs := job.Script
	if !filepath.IsAbs(scriptAbs) {
		scriptAbs = filepath.Join(dir, job.Script)
	}
	raw, err := os.ReadFile(scriptAbs)
	if err != nil {
		return nil, fmt.Errorf("read script %q: %w", job.Script, err)
	}
	src := string(raw)

	if strings.TrimSpace(job.ID) == "" {
		base := strings.TrimSuffix(filepath.Base(job.Script), filepath.Ext(job.Script))
		job.ID = sanitizeOpenAPIIdent(base)
		if job.ID == "" {
			job.ID = "job"
		}
	}
	if strings.TrimSpace(job.Cron) == "" {
		if inferred := inferScheduleCron(src); inferred != "" {
			job.Cron = inferred
			job.Kind = "cron"
		}
	}
	if strings.TrimSpace(job.Cron) != "" {
		if _, cerr := parseCronSchedule(job.Cron); cerr != nil {
			return nil, fmt.Errorf("invalid cron %q: %w", job.Cron, cerr)
		}
		job.Kind = "cron"
	} else if job.Kind == "" {
		job.Kind = "watch"
	}
	if !job.Enabled {
		job.Enabled = true
	}
	if job.CreatedAt == "" {
		job.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}

	jobs, err := ListDaemonJobs(dir)
	if err != nil {
		return nil, err
	}
	updated := false
	for i := range jobs {
		if jobs[i].ID == job.ID {
			jobs[i] = job
			updated = true
			break
		}
	}
	if !updated {
		jobs = append(jobs, job)
	}
	if err := saveDaemonJobs(dir, jobs); err != nil {
		return nil, err
	}
	return &job, nil
}

// RemoveDaemonJob removes a job by ID from <dir>/.sos/daemon/jobs.json.
func RemoveDaemonJob(dir, id string) error {
	jobs, err := ListDaemonJobs(dir)
	if err != nil {
		return err
	}
	out := make([]DaemonJob, 0, len(jobs))
	found := false
	for _, j := range jobs {
		if j.ID == id {
			found = true
			continue
		}
		out = append(out, j)
	}
	if !found {
		return fmt.Errorf("daemon job %q not found", id)
	}
	return saveDaemonJobs(dir, out)
}

// ListDaemonJobs returns all registered local daemon jobs.
func ListDaemonJobs(dir string) ([]DaemonJob, error) {
	path := filepath.Join(daemonStateDir(dir), "jobs.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []DaemonJob{}, nil
		}
		return nil, err
	}
	var jobs []DaemonJob
	if err := json.Unmarshal(raw, &jobs); err != nil {
		return nil, err
	}
	if jobs == nil {
		jobs = []DaemonJob{}
	}
	return jobs, nil
}

func saveDaemonJobs(dir string, jobs []DaemonJob) error {
	stateDir := daemonStateDir(dir)
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(jobs, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(stateDir, "jobs.json"), append(data, '\n'), 0o644)
}

func appendDaemonJSONL(dir, filename string, rec any) error {
	stateDir := daemonStateDir(dir)
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(stateDir, filename), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(b, '\n'))
	return err
}

// ListDaemonHistory reads recent job run records (newest first).
func ListDaemonHistory(dir string, limit int) ([]DaemonRunRecord, error) {
	path := filepath.Join(daemonStateDir(dir), "history.jsonl")
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []DaemonRunRecord{}, nil
		}
		return nil, err
	}
	var all []DaemonRunRecord
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var rec DaemonRunRecord
		if json.Unmarshal([]byte(line), &rec) == nil {
			all = append(all, rec)
		}
	}
	// Reverse to newest first.
	for i, j := 0, len(all)-1; i < j; i, j = i+1, j-1 {
		all[i], all[j] = all[j], all[i]
	}
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}

// ListDaemonAlerts reads recent failure alerts (newest first).
func ListDaemonAlerts(dir string, limit int) ([]DaemonAlert, error) {
	path := filepath.Join(daemonStateDir(dir), "alerts.jsonl")
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return []DaemonAlert{}, nil
		}
		return nil, err
	}
	var all []DaemonAlert
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var rec DaemonAlert
		if json.Unmarshal([]byte(line), &rec) == nil {
			all = append(all, rec)
		}
	}
	for i, j := 0, len(all)-1; i < j; i, j = i+1, j-1 {
		all[i], all[j] = all[j], all[i]
	}
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}

// DaemonRunner evaluates and executes local watcher & cron-scheduled SysOneScript jobs.
type DaemonRunner struct {
	Dir       string
	Snapshots bool
}

// NewDaemonRunner creates a local daemon runner rooted at dir.
func NewDaemonRunner(dir string) *DaemonRunner {
	if dir == "" {
		dir = "."
	}
	return &DaemonRunner{Dir: dir, Snapshots: true}
}

// Tick evaluates all enabled jobs at timestamp now, runs every due cron job
// (deduplicated per minute) and every folder-watcher job, records run history
// & failure alerts, and updates jobs.json.
func (d *DaemonRunner) Tick(ctx context.Context, now time.Time) ([]DaemonRunRecord, error) {
	jobs, err := ListDaemonJobs(d.Dir)
	if err != nil {
		return nil, err
	}
	minuteKey := now.UTC().Format("2006-01-02T15:04")
	var ran []DaemonRunRecord
	changed := false

	for i := range jobs {
		job := &jobs[i]
		if !job.Enabled {
			continue
		}
		due := false
		if job.Kind == "cron" && strings.TrimSpace(job.Cron) != "" {
			if job.LastMinuteKey == minuteKey {
				continue
			}
			ok, merr := CronMatches(job.Cron, now)
			if merr != nil {
				continue
			}
			due = ok
		} else {
			due = true
		}
		if !due {
			continue
		}

		rec := d.executeJob(ctx, job, now)
		ran = append(ran, rec)
		job.LastRunAt = now.UTC().Format(time.RFC3339)
		job.LastStatus = rec.Status
		job.LastError = rec.Error
		if job.Kind == "cron" {
			job.LastMinuteKey = minuteKey
		}
		changed = true

		_ = appendDaemonJSONL(d.Dir, "history.jsonl", rec)
		if rec.Status == "error" {
			_ = appendDaemonJSONL(d.Dir, "alerts.jsonl", DaemonAlert{
				Timestamp: now.UTC().Format(time.RFC3339),
				JobID:     job.ID,
				Script:    job.Script,
				Severity:  "error",
				Message:   rec.Error,
			})
		}
	}

	if changed {
		if err := saveDaemonJobs(d.Dir, jobs); err != nil {
			return ran, err
		}
	}
	return ran, nil
}

// Run polls continuously at interval until ctx is canceled.
func (d *DaemonRunner) Run(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	if _, err := d.Tick(ctx, time.Now()); err != nil {
		return err
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case t := <-ticker.C:
			if _, err := d.Tick(ctx, t); err != nil {
				return err
			}
		}
	}
}

func (d *DaemonRunner) executeJob(ctx context.Context, job *DaemonJob, now time.Time) DaemonRunRecord {
	start := time.Now()
	rec := DaemonRunRecord{
		JobID:     job.ID,
		Script:    job.Script,
		Kind:      job.Kind,
		StartedAt: now.UTC().Format(time.RFC3339),
	}

	scriptAbs := job.Script
	if !filepath.IsAbs(scriptAbs) {
		scriptAbs = filepath.Join(d.Dir, job.Script)
	}
	raw, err := os.ReadFile(scriptAbs)
	if err != nil {
		rec.Status = "error"
		rec.Error = fmt.Sprintf("read script: %v", err)
		rec.DurationMs = time.Since(start).Milliseconds()
		return rec
	}

	an, err := Analyze(ctx, string(raw), AnalyzeOptions{
		Config: sosconfig.Effective{Interpretation: "assisted", Runtime: "explicit"},
		Dir:    d.Dir,
	})
	if err != nil {
		rec.Status = "error"
		rec.Error = err.Error()
		rec.DurationMs = time.Since(start).Milliseconds()
		return rec
	}

	execSource := extractDaemonTickSource(an.Canonical)
	prog, diags := LoadProgram(scriptAbs, execSource)
	if prog == nil || len(diags) > 0 {
		rec.Status = "error"
		if len(diags) > 0 {
			rec.Error = diags[0].Message
		} else {
			rec.Error = "failed to load program"
		}
		rec.DurationMs = time.Since(start).Milliseconds()
		return rec
	}

	var outBuf, errBuf bytes.Buffer
	res, runErr := Run(ctx, prog, Options{
		Dir:        d.Dir,
		SourcePath: scriptAbs,
		Stdout:     &outBuf,
		Stderr:     &errBuf,
		Clock:      NewVirtualClock(now),
		Explain:    true,
		Snapshot:   d.Snapshots,
		Config:     &sosconfig.Effective{ExternalNetwork: true},
	})
	rec.DurationMs = time.Since(start).Milliseconds()
	if runErr != nil {
		rec.Status = "error"
		rec.Error = runErr.Error()
		return rec
	}
	rec.Status = "ok"
	if res != nil {
		rec.SnapshotID = res.SnapshotID
		if len(res.ExplainSteps) > 0 {
			rec.Summary = res.ExplainSteps[len(res.ExplainSteps)-1].Summary
		} else if outStr := strings.TrimSpace(outBuf.String()); outStr != "" {
			rec.Summary = outStr
		} else {
			rec.Summary = "completed"
		}
	}
	return rec
}

// extractDaemonTickSource unwraps top-level `for each tick from schedule_ticks:`
// bodies so the daemon runner executes one deterministic tick per cron match.
func extractDaemonTickSource(canonical string) string {
	if !strings.Contains(canonical, "for each tick from ") {
		return canonical
	}
	var body []string
	inLoop := false
	for _, ln := range strings.Split(canonical, "\n") {
		if strings.HasPrefix(strings.TrimSpace(ln), "for each tick from ") {
			inLoop = true
			continue
		}
		if inLoop {
			if strings.HasPrefix(ln, "  ") {
				body = append(body, strings.TrimPrefix(ln, "  "))
			} else if strings.TrimSpace(ln) != "" {
				break
			}
		}
	}
	if len(body) == 0 {
		return canonical
	}
	return strings.Join(body, "\n") + "\n"
}
