package sos

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	tplSectionOpenRe = regexp.MustCompile(`\{\{([#^])([A-Za-z0-9_.-]+)\}\}`)
	tplVarRe         = regexp.MustCompile(`\{\{\s*([A-Za-z0-9_.-]+)\s*\}\}`)
)

// renderTemplateText renders a lightweight Mustache-style template with:
//   - {{field}} and {{nested.field}} substitution
//   - {{#section}}...{{/section}} list iteration and truthy conditionals
//   - {{^section}}...{{/section}} empty / falsy fallback blocks
func renderTemplateText(tpl string, data any) string {
	return renderTemplateWithStack(tpl, []any{data})
}

func renderTemplateWithStack(tpl string, stack []any) string {
	// 1. Expand top-level {{#key}}...{{/key}} and {{^key}}...{{/key}} sections.
	var out strings.Builder
	pos := 0
	for pos < len(tpl) {
		loc := tplSectionOpenRe.FindStringSubmatchIndex(tpl[pos:])
		if loc == nil {
			out.WriteString(tpl[pos:])
			break
		}
		start := pos + loc[0]
		endOpen := pos + loc[1]
		kind := tpl[pos+loc[2] : pos+loc[3]]
		key := tpl[pos+loc[4] : pos+loc[5]]
		closeTag := "{{/" + key + "}}"
		closeIdx := strings.Index(tpl[endOpen:], closeTag)
		if closeIdx < 0 {
			out.WriteString(tpl[pos:endOpen])
			pos = endOpen
			continue
		}
		out.WriteString(tpl[pos:start])
		inner := tpl[endOpen : endOpen+closeIdx]
		val, found := lookupTemplateValue(stack, key)

		if kind == "#" {
			if found {
				switch v := val.(type) {
				case []any:
					for _, elem := range v {
						out.WriteString(renderTemplateWithStack(inner, append(stack, elem)))
					}
				case map[string]any:
					if len(v) > 0 {
						out.WriteString(renderTemplateWithStack(inner, append(stack, v)))
					}
				default:
					if isTemplateTruthy(v) {
						out.WriteString(renderTemplateWithStack(inner, stack))
					}
				}
			}
		} else {
			// Inverted section {{^key}}...{{/key}}
			if !found || !isTemplateTruthy(val) {
				out.WriteString(renderTemplateWithStack(inner, stack))
			}
		}
		pos = endOpen + closeIdx + len(closeTag)
	}

	// 2. Substitute {{key}} variables.
	return tplVarRe.ReplaceAllStringFunc(out.String(), func(tok string) string {
		m := tplVarRe.FindStringSubmatch(tok)
		if len(m) != 2 {
			return tok
		}
		if v, ok := lookupTemplateValue(stack, m[1]); ok && v != nil {
			return display(v)
		}
		return ""
	})
}

func lookupTemplateValue(stack []any, key string) (any, bool) {
	if key == "." {
		if len(stack) == 0 {
			return nil, false
		}
		return stack[len(stack)-1], true
	}
	parts := strings.Split(key, ".")
	for i := len(stack) - 1; i >= 0; i-- {
		cur := stack[i]
		matched := true
		for _, p := range parts {
			m, ok := cur.(map[string]any)
			if !ok {
				matched = false
				break
			}
			next, exists := m[p]
			if !exists {
				matched = false
				break
			}
			cur = next
		}
		if matched {
			return cur, true
		}
	}
	return nil, false
}

func isTemplateTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return strings.TrimSpace(x) != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	case float64:
		return x != 0
	case int:
		return x != 0
	default:
		return fmt.Sprint(x) != ""
	}
}
