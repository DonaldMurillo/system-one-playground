package sos

import (
	"fmt"
	"path/filepath"
	"strings"
)

// SandboxPolicy defines explicit workspace safety boundaries enforced at
// runtime before any filesystem mutation, catalog write, or outbound HTTP call.
type SandboxPolicy struct {
	// ReadOnly blocks all file writes, appends, moves, deletes, and catalog mutations.
	ReadOnly bool `json:"readOnly"`
	// AllowedWriteDirs optionally restricts file writes to specific directories
	// (relative to Options.Dir or absolute). Empty allows writes inside the workspace.
	AllowedWriteDirs []string `json:"allowedWriteDirs,omitempty"`
	// DenyNetwork blocks outbound HTTP/OpenAPI requests.
	DenyNetwork bool `json:"denyNetwork"`
	// AutoSnapshot automatically creates a `.sos/snapshots/` backup before
	// modifying or overwriting any file so runs can always be rolled back.
	AutoSnapshot bool `json:"autoSnapshot"`
}

// SandboxViolationError is returned when an operation violates SandboxPolicy.
type SandboxViolationError struct {
	Kind   string `json:"kind"` // "write" | "delete" | "catalog" | "network"
	Target string `json:"target"`
	Reason string `json:"reason"`
}

func (e *SandboxViolationError) Error() string {
	return fmt.Sprintf("sandbox blocked %s on %q: %s", e.Kind, e.Target, e.Reason)
}

func (p *SandboxPolicy) checkWrite(baseDir, absPath, kind string) error {
	if p == nil {
		return nil
	}
	display := absPath
	if baseDir != "" {
		if absBase, err := filepath.Abs(baseDir); err == nil {
			if rel, err := filepath.Rel(absBase, absPath); err == nil && !strings.HasPrefix(rel, "..") {
				display = filepath.ToSlash(rel)
			}
		}
	}
	if p.ReadOnly {
		return &SandboxViolationError{
			Kind:   kind,
			Target: display,
			Reason: "workspace sandbox is in read-only mode (disable --read-only or Read-Only toggle to allow writes)",
		}
	}
	if len(p.AllowedWriteDirs) > 0 {
		cleanTarget, err := filepath.Abs(absPath)
		if err != nil {
			cleanTarget = filepath.Clean(absPath)
		}
		allowed := false
		for _, dir := range p.AllowedWriteDirs {
			d := strings.TrimSpace(dir)
			if d == "" {
				continue
			}
			if !filepath.IsAbs(d) && baseDir != "" {
				d = filepath.Join(baseDir, d)
			}
			absAllowed, err := filepath.Abs(d)
			if err != nil {
				continue
			}
			rel, err := filepath.Rel(absAllowed, cleanTarget)
			if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				allowed = true
				break
			}
		}
		if !allowed {
			return &SandboxViolationError{
				Kind:   kind,
				Target: display,
				Reason: fmt.Sprintf("path is outside allowed write directories (%s)", strings.Join(p.AllowedWriteDirs, ", ")),
			}
		}
	}
	return nil
}

func (p *SandboxPolicy) checkNetwork(targetURL string) error {
	if p == nil || !p.DenyNetwork {
		return nil
	}
	return &SandboxViolationError{
		Kind:   "network",
		Target: targetURL,
		Reason: "outbound network access is disabled by sandbox policy",
	}
}

// checkWriteAllowed validates SandboxPolicy for a mutating path and records an
// automatic pre-write snapshot backup when AutoSnapshot (or Options.Snapshot) is enabled.
func (r *runtime) checkWriteAllowed(absPath, kind string) error {
	if r == nil {
		return nil
	}
	if r.opts.Sandbox != nil {
		if err := r.opts.Sandbox.checkWrite(r.opts.Dir, absPath, kind); err != nil {
			return err
		}
		if r.opts.Sandbox.AutoSnapshot && !r.opts.DryRun && r.snapshot == nil {
			if ws, err := BeginWorkspaceSnapshot(r.opts.Dir, filepath.Base(r.opts.SourcePath)); err == nil {
				r.snapshot = ws
			}
		}
	}
	r.snapshotBeforeWrite(absPath)
	return nil
}

func (r *runtime) checkNetworkAllowed(targetURL string) error {
	if r == nil || r.opts.Sandbox == nil {
		return nil
	}
	return r.opts.Sandbox.checkNetwork(targetURL)
}
