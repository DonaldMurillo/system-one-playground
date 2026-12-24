package sos

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// pivotRows transforms a list of row records into a cross-tabulated matrix
// grouped by rowField across colField, aggregating valField via sum, count, or
// average. The resulting list of records can be saved directly to .xlsx, .csv,
// .json, or rendered as a Markdown table.
func pivotRows(rows []any, rowField, colField, aggOp, valField string) ([]any, error) {
	mode := strings.ToLower(strings.TrimSpace(aggOp))
	switch mode {
	case "summing", "sum":
		mode = "sum"
	case "counting", "count":
		mode = "count"
	case "averaging", "average", "avg":
		mode = "average"
	default:
		return nil, fmt.Errorf("pivot: unsupported aggregation %q (expected summing, counting, or averaging)", aggOp)
	}

	type cell struct {
		sum   float64
		count int
	}

	rowOrder := []string{}
	rowSeen := map[string]bool{}
	colSet := map[string]bool{}
	grid := map[string]map[string]*cell{}

	for _, raw := range rows {
		rec, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		rKey := fmt.Sprint(rec[rowField])
		cKey := fmt.Sprint(rec[colField])
		if !rowSeen[rKey] {
			rowSeen[rKey] = true
			rowOrder = append(rowOrder, rKey)
			grid[rKey] = map[string]*cell{}
		}
		colSet[cKey] = true
		c := grid[rKey][cKey]
		if c == nil {
			c = &cell{}
			grid[rKey][cKey] = c
		}
		c.count++
		if mode != "count" {
			if n, ok := number(rec[valField]); ok {
				c.sum += n
			}
		}
	}

	colOrder := make([]string, 0, len(colSet))
	for c := range colSet {
		colOrder = append(colOrder, c)
	}
	sort.Strings(colOrder)

	out := make([]any, 0, len(rowOrder))
	for _, rKey := range rowOrder {
		rowRec := map[string]any{
			rowField: rKey,
		}
		rowSum := 0.0
		rowCount := 0
		for _, cKey := range colOrder {
			c := grid[rKey][cKey]
			if c == nil {
				rowRec[cKey] = float64(0)
				continue
			}
			rowSum += c.sum
			rowCount += c.count
			switch mode {
			case "count":
				rowRec[cKey] = float64(c.count)
			case "sum":
				rowRec[cKey] = round2(c.sum)
			case "average":
				if c.count > 0 {
					rowRec[cKey] = round2(c.sum / float64(c.count))
				} else {
					rowRec[cKey] = float64(0)
				}
			}
		}
		switch mode {
		case "count":
			rowRec["total"] = float64(rowCount)
		case "sum":
			rowRec["total"] = round2(rowSum)
		case "average":
			if rowCount > 0 {
				rowRec["total"] = round2(rowSum / float64(rowCount))
			} else {
				rowRec["total"] = float64(0)
			}
		}
		out = append(out, rowRec)
	}
	return out, nil
}

// diffRows compares oldRows against newRows keyed by keyField and returns a
// structured diff record with added, removed, changed, unchanged, and summary.
func diffRows(oldRows, newRows []any, keyField string) (map[string]any, error) {
	oldOrder := []string{}
	oldMap := map[string]map[string]any{}
	for _, raw := range oldRows {
		rec, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		k := fmt.Sprint(rec[keyField])
		if _, exists := oldMap[k]; !exists {
			oldOrder = append(oldOrder, k)
		}
		oldMap[k] = rec
	}

	newOrder := []string{}
	newMap := map[string]map[string]any{}
	for _, raw := range newRows {
		rec, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		k := fmt.Sprint(rec[keyField])
		if _, exists := newMap[k]; !exists {
			newOrder = append(newOrder, k)
		}
		newMap[k] = rec
	}

	added := []any{}
	removed := []any{}
	changed := []any{}
	unchanged := []any{}

	for _, k := range oldOrder {
		oldRec := oldMap[k]
		newRec, exists := newMap[k]
		if !exists {
			removed = append(removed, oldRec)
			continue
		}
		fieldDiffs := map[string]any{}
		allKeys := map[string]bool{}
		for fk := range oldRec {
			allKeys[fk] = true
		}
		for fk := range newRec {
			allKeys[fk] = true
		}
		for fk := range allKeys {
			if fk == keyField {
				continue
			}
			ov, okO := oldRec[fk]
			nv, okN := newRec[fk]
			if !okO || !okN || !diffValuesEqual(ov, nv) {
				fieldDiffs[fk] = map[string]any{"from": ov, "to": nv}
			}
		}
		if len(fieldDiffs) > 0 {
			changed = append(changed, map[string]any{
				"key":     k,
				"before":  oldRec,
				"after":   newRec,
				"changes": fieldDiffs,
			})
		} else {
			unchanged = append(unchanged, newRec)
		}
	}

	for _, k := range newOrder {
		if _, exists := oldMap[k]; !exists {
			added = append(added, newMap[k])
		}
	}

	return map[string]any{
		"added":     added,
		"removed":   removed,
		"changed":   changed,
		"unchanged": unchanged,
		"summary": map[string]any{
			"added":     float64(len(added)),
			"removed":   float64(len(removed)),
			"changed":   float64(len(changed)),
			"unchanged": float64(len(unchanged)),
		},
	}, nil
}

func diffValuesEqual(a, b any) bool {
	if na, okA := number(a); okA {
		if nb, okB := number(b); okB {
			return math.Abs(na-nb) < 1e-9
		}
	}
	return fmt.Sprint(a) == fmt.Sprint(b)
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

// joinRows joins leftRows with rightRows on keyField using explicit SQL-style
// join semantics: "inner", "left", or "anti" (rows in left with no match in right).
func joinRows(leftRows, rightRows []any, keyField, mode string) ([]any, error) {
	m := strings.ToLower(strings.TrimSpace(mode))
	if m != "inner" && m != "left" && m != "anti" {
		return nil, fmt.Errorf("join: unsupported mode %q (expected inner, left, or anti)", mode)
	}
	rightIndex := map[string][]map[string]any{}
	for _, raw := range rightRows {
		rm, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("join requires lists of records")
		}
		if kv, exists := rm[keyField]; exists && kv != nil {
			k := display(kv)
			rightIndex[k] = append(rightIndex[k], rm)
		}
	}

	out := []any{}
	for _, raw := range leftRows {
		lm, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("join requires lists of records")
		}
		var matches []map[string]any
		if kv, exists := lm[keyField]; exists && kv != nil {
			matches = rightIndex[display(kv)]
		}

		switch m {
		case "anti":
			if len(matches) == 0 {
				cp := make(map[string]any, len(lm))
				for k, v := range lm {
					cp[k] = v
				}
				out = append(out, cp)
			}
		case "inner":
			for _, rm := range matches {
				out = append(out, combineJoinRecord(lm, rm, keyField, false))
			}
		case "left":
			if len(matches) == 0 {
				cp := make(map[string]any, len(lm)+1)
				for k, v := range lm {
					cp[k] = v
				}
				cp["matched"] = false
				out = append(out, cp)
			} else {
				for _, rm := range matches {
					out = append(out, combineJoinRecord(lm, rm, keyField, true))
				}
			}
		}
	}
	return out, nil
}

func combineJoinRecord(left, right map[string]any, keyField string, markMatched bool) map[string]any {
	res := make(map[string]any, len(left)+len(right)+1)
	for k, v := range left {
		res[k] = v
	}
	for k, v := range right {
		if k == keyField {
			continue
		}
		if _, exists := res[k]; exists {
			res["right_"+k] = v
		} else {
			res[k] = v
		}
	}
	if markMatched {
		res["matched"] = true
	}
	return res
}

