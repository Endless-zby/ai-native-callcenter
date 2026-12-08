// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// TemplateContext is what a custom delivery body can read. CDR is the stored
// CDR JSON; the rest are the delivery envelope the worker already knows.
type TemplateContext struct {
	DeliveryID     uuid.UUID
	SubscriptionID uuid.UUID
	Revision       int
	Attempt        int
	CDR            []byte
	Tasks          []byte
}

// ValidateTemplate checks that a template is a JSON document once placeholders
// are replaced. It does not require a placeholder's path to exist at runtime:
// cdr.userData may grow, and a missing path is a delivery-time error rather
// than a reason to refuse the subscription.
func ValidateTemplate(template string) error {
	if strings.TrimSpace(template) == "" {
		return nil
	}
	_, err := renderTemplate(template, nil, true)
	return err
}

// RenderTemplate expands {path} placeholders in a custom body.
//
// A placeholder inside a JSON string is replaced by the escaped text; one
// outside is replaced by the JSON value, so both:
//
//	{"call":"{cdr.callId}"}
//	{"duration":{cdr.totalSec}}
//
// are valid. Placeholder braces that are not a path (ordinary JSON object
// punctuation) are left alone.
func RenderTemplate(template string, ctx TemplateContext) ([]byte, error) {
	rendered, err := renderTemplate(template, templateResolver(ctx), false)
	if err != nil {
		return nil, err
	}
	if !json.Valid([]byte(rendered)) {
		return nil, fmt.Errorf("rendered body is not JSON")
	}
	return []byte(rendered), nil
}

func renderTemplate(template string, resolve func(string) (any, error), validate bool) (string, error) {
	var out strings.Builder
	inString := false
	escaped := false
	for i := 0; i < len(template); i++ {
		c := template[i]
		if escaped {
			out.WriteByte(c)
			escaped = false
			continue
		}
		if inString && c == '\\' {
			out.WriteByte(c)
			escaped = true
			continue
		}
		if c == '"' {
			inString = !inString
			out.WriteByte(c)
			continue
		}
		if c != '{' {
			out.WriteByte(c)
			continue
		}
		end := strings.IndexByte(template[i+1:], '}')
		if end < 0 {
			out.WriteByte(c)
			continue
		}
		name := strings.TrimSpace(template[i+1 : i+1+end])
		if !isPlaceholderPath(name) {
			out.WriteByte(c)
			continue
		}
		if validate {
			if !isPlaceholderRoot(name) {
				return "", fmt.Errorf("unknown placeholder {%s}", name)
			}
			if inString {
				out.WriteString("x")
			} else {
				out.WriteString("null")
			}
		} else {
			value, err := resolve(name)
			if err != nil {
				return "", err
			}
			if inString {
				out.WriteString(escapeJSONText(textValue(value)))
			} else {
				encoded, err := json.Marshal(value)
				if err != nil {
					return "", fmt.Errorf("encode placeholder {%s}: %w", name, err)
				}
				out.Write(encoded)
			}
		}
		i += end + 1
	}
	rendered := out.String()
	if !json.Valid([]byte(rendered)) {
		return "", fmt.Errorf("body is not valid JSON")
	}
	return rendered, nil
}

func isPlaceholderPath(name string) bool {
	if name == "" {
		return false
	}
	for _, part := range strings.Split(name, ".") {
		if part == "" {
			return false
		}
		for _, r := range part {
			if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' && r != '-' {
				return false
			}
		}
	}
	return true
}

func isPlaceholderRoot(name string) bool {
	switch name {
	case "deliveryId", "subscriptionId", "revision", "attempt", "tasks":
		return true
	}
	return name == "cdr" || strings.HasPrefix(name, "cdr.") || strings.HasPrefix(name, "tasks.")
}

func escapeJSONText(value string) string {
	encoded, _ := json.Marshal(value)
	if len(encoded) >= 2 {
		return string(encoded[1 : len(encoded)-1])
	}
	return ""
}

func textValue(value any) string {
	switch typed := value.(type) {
	case nil:
		return "null"
	case string:
		return typed
	case json.Number:
		return typed.String()
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(typed)
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return ""
		}
		return string(encoded)
	}
}

func resolvePath(name, path string, current any) (any, error) {
	for _, part := range strings.Split(path, ".") {
		switch value := current.(type) {
		case map[string]any:
			next, ok := value[part]
			if !ok {
				return nil, fmt.Errorf("unknown placeholder {%s}", name)
			}
			current = next
		case []any:
			index, err := strconv.Atoi(part)
			if err != nil || index < 0 || index >= len(value) {
				return nil, fmt.Errorf("unknown placeholder {%s}", name)
			}
			current = value[index]
		default:
			return nil, fmt.Errorf("unknown placeholder {%s}", name)
		}
	}
	return current, nil
}

func templateResolver(ctx TemplateContext) func(string) (any, error) {
	var cdr map[string]any
	if len(ctx.CDR) > 0 {
		_ = json.Unmarshal(ctx.CDR, &cdr)
	}
	return func(name string) (any, error) {
		switch name {
		case "deliveryId":
			return ctx.DeliveryID.String(), nil
		case "subscriptionId":
			return ctx.SubscriptionID.String(), nil
		case "revision":
			return ctx.Revision, nil
		case "attempt":
			return ctx.Attempt, nil
		}
		if name == "cdr" {
			return cdr, nil
		}
		if name == "tasks" || strings.HasPrefix(name, "tasks.") {
			var tasks any
			if len(ctx.Tasks) > 0 {
				_ = json.Unmarshal(ctx.Tasks, &tasks)
			}
			if name == "tasks" {
				return tasks, nil
			}
			return resolvePath(name, strings.TrimPrefix(name, "tasks."), tasks)
		}
		parts := strings.Split(strings.TrimPrefix(name, "cdr."), ".")
		var current any = cdr
		for _, part := range parts {
			switch value := current.(type) {
			case map[string]any:
				next, ok := value[part]
				if !ok {
					return nil, fmt.Errorf("unknown placeholder {%s}", name)
				}
				current = next
			case []any:
				index, err := strconv.Atoi(part)
				if err != nil || index < 0 || index >= len(value) {
					return nil, fmt.Errorf("unknown placeholder {%s}", name)
				}
				current = value[index]
			default:
				return nil, fmt.Errorf("unknown placeholder {%s}", name)
			}
		}
		return current, nil
	}
}
