package sos

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	dateDaysSinceRe  = regexp.MustCompile(`(?i)^days\s+since\s+(.+)$`)
	dateDaysUntilRe  = regexp.MustCompile(`(?i)^days\s+until\s+(.+)$`)
	dateBeforeToday  = regexp.MustCompile(`(?i)^(.+?)\s+is\s+before\s+today$`)
	dateAfterToday   = regexp.MustCompile(`(?i)^(.+?)\s+is\s+after\s+today$`)
	dateWithinLastRe = regexp.MustCompile(`(?i)^(.+?)\s+is\s+within\s+(?:the\s+)?last\s+(\d+)\s+days?$`)
	dateISODateRe    = regexp.MustCompile(`(?i)^iso_date\s+of\s+(.+)$`)
	dateTodayWordRe  = regexp.MustCompile(`\btoday\b`)
)

// parseFlexibleDate parses common office date strings and timestamps into a UTC
// calendar midnight time.Time.
func parseFlexibleDate(v any) (time.Time, bool) {
	switch x := v.(type) {
	case time.Time:
		u := x.UTC()
		return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC), true
	case float64:
		// Excel serial date numbers (days since 1899-12-30 UTC; 1970..2064 range).
		if x >= 25569 && x <= 60000 {
			days := int(x)
			epoch := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC)
			return epoch.AddDate(0, 0, days), true
		}
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return time.Time{}, false
		}
		layouts := []string{
			"2006-01-02",
			time.RFC3339,
			"2006-01-02 15:04:05",
			"2006/01/02",
			"2006.01.02",
			"01/02/2006",
			"1/2/2006",
			"01-02-2006",
			"1-2-2006",
			"01/02/06",
			"1/2/06",
			"Jan 2, 2006",
			"Jan 02, 2006",
			"January 2, 2006",
			"2 Jan 2006",
			"02 Jan 2006",
			"2 January 2006",
			"02-Jan-2006",
			"2-Jan-2006",
			"02-Jan-06",
			"2-Jan-06",
		}
		for _, layout := range layouts {
			if t, err := time.Parse(layout, s); err == nil {
				u := t.UTC()
				return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC), true
			}
		}
		// Handle RFC3339 prefix with date-only fallback (e.g. "2026-12-20T...").
		if len(s) >= 10 {
			if t, err := time.Parse("2006-01-02", s[:10]); err == nil {
				return t.UTC(), true
			}
		}
	}
	return time.Time{}, false
}

func isDateFieldName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	return strings.Contains(low, "date") || strings.Contains(low, "time") ||
		low == "due" || low == "deadline" || low == "start" || low == "end" ||
		low == "created" || low == "updated" || low == "timestamp"
}

func containsDateSugarKeyword(expr string) bool {
	low := strings.ToLower(expr)
	return strings.Contains(low, "is before today") ||
		strings.Contains(low, "is after today") ||
		strings.Contains(low, "is within last ") ||
		strings.Contains(low, "is within the last ")
}

func dateBoolVal(v any) bool {
	b, ok := v.(bool)
	return ok && b
}

// evalDateSugar evaluates natural office date/aging expressions (`days since`,
// `days until`, `is before today`, `is after today`, `is within last N days`)
// anchored to the runtime's deterministic clock, including inside compound
// boolean `and` / `or` predicates.
func evalDateSugar(expr string, now time.Time, evalSub func(string) (any, error)) (any, bool, error) {
	trimmed := strings.TrimSpace(expr)
	if containsDateSugarKeyword(trimmed) {
		if left, right, ok := splitOutside(trimmed, " or "); ok {
			lv, err := evalSub(left)
			if err != nil {
				return nil, true, err
			}
			if dateBoolVal(lv) {
				return true, true, nil
			}
			rv, err := evalSub(right)
			if err != nil {
				return nil, true, err
			}
			return dateBoolVal(rv), true, nil
		}
		if left, right, ok := splitOutside(trimmed, " and "); ok {
			lv, err := evalSub(left)
			if err != nil {
				return nil, true, err
			}
			if !dateBoolVal(lv) {
				return false, true, nil
			}
			rv, err := evalSub(right)
			if err != nil {
				return nil, true, err
			}
			return dateBoolVal(rv), true, nil
		}
	}
	u := now.UTC()
	today := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)

	if m := dateISODateRe.FindStringSubmatch(trimmed); len(m) == 2 {
		v, err := evalSub(m[1])
		if err != nil {
			return nil, true, err
		}
		if dt, ok := parseFlexibleDate(v); ok {
			return dt.Format("2006-01-02"), true, nil
		}
		return display(v), true, nil
	}
	if m := dateDaysSinceRe.FindStringSubmatch(trimmed); len(m) == 2 {
		v, err := evalSub(m[1])
		if err != nil {
			return nil, true, err
		}
		dt, ok := parseFlexibleDate(v)
		if !ok {
			return nil, true, fmt.Errorf("days since: cannot parse date %v", v)
		}
		return float64(int(today.Sub(dt).Hours() / 24)), true, nil
	}
	if m := dateDaysUntilRe.FindStringSubmatch(trimmed); len(m) == 2 {
		v, err := evalSub(m[1])
		if err != nil {
			return nil, true, err
		}
		dt, ok := parseFlexibleDate(v)
		if !ok {
			return nil, true, fmt.Errorf("days until: cannot parse date %v", v)
		}
		return float64(int(dt.Sub(today).Hours() / 24)), true, nil
	}
	if m := dateBeforeToday.FindStringSubmatch(trimmed); len(m) == 2 {
		v, err := evalSub(m[1])
		if err != nil {
			return nil, true, err
		}
		dt, ok := parseFlexibleDate(v)
		if !ok {
			return false, true, nil
		}
		return dt.Before(today), true, nil
	}
	if m := dateAfterToday.FindStringSubmatch(trimmed); len(m) == 2 {
		v, err := evalSub(m[1])
		if err != nil {
			return nil, true, err
		}
		dt, ok := parseFlexibleDate(v)
		if !ok {
			return false, true, nil
		}
		return dt.After(today), true, nil
	}
	if m := dateWithinLastRe.FindStringSubmatch(trimmed); len(m) == 3 {
		v, err := evalSub(m[1])
		if err != nil {
			return nil, true, err
		}
		days, err := strconv.Atoi(m[2])
		if err != nil {
			return nil, true, err
		}
		dt, ok := parseFlexibleDate(v)
		if !ok {
			return false, true, nil
		}
		diff := int(today.Sub(dt).Hours() / 24)
		return diff >= 0 && diff <= days, true, nil
	}
	return nil, false, nil
}

// splitGroupKeyExprs splits multi-key group clauses such as "department, status"
// or "department and status" into individual key expressions.
func splitGroupKeyExprs(expr string) []string {
	s := strings.TrimSpace(expr)
	if s == "" {
		return nil
	}
	if strings.Contains(s, ",") {
		parts := strings.Split(s, ",")
		var out []string
		for _, p := range parts {
			if t := strings.TrimSpace(p); t != "" {
				out = append(out, t)
			}
		}
		if len(out) > 1 {
			return out
		}
	}
	low := strings.ToLower(s)
	if strings.Contains(low, " and ") {
		parts := regexp.MustCompile(`(?i)\s+and\s+`).Split(s, -1)
		var out []string
		allSimple := true
		for _, p := range parts {
			t := strings.TrimSpace(p)
			if t == "" || !regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*$`).MatchString(t) {
				allSimple = false
				break
			}
			out = append(out, t)
		}
		if allSimple && len(out) > 1 {
			return out
		}
	}
	return []string{s}
}

