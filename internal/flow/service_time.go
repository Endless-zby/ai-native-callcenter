// SPDX-License-Identifier: Apache-2.0

package flow

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var englishClock = regexp.MustCompile(`(?i)([0-9]{1,2})(?::([0-9]{2}))?\s*(am|pm)`)

var spokenClock = regexp.MustCompile(`(?i)(凌晨|早上|早晨|上午|中午|下午|晚上|夜里|am|pm)?\s*([0-9零〇一二两三四五六七八九十]{1,3})(?:[:：点時时])\s*(半|一刻|三刻|[0-9零〇一二两三四五六七八九十]{1,3})?(?:分)?\s*(am|pm)?`)

func spokenNumber(s string) (int, error) {
	if n, err := strconv.Atoi(s); err == nil {
		return n, nil
	}
	digits := map[rune]int{'零': 0, '〇': 0, '一': 1, '二': 2, '两': 2, '三': 3, '四': 4, '五': 5, '六': 6, '七': 7, '八': 8, '九': 9}
	if s == "十" {
		return 10, nil
	}
	if strings.Contains(s, "十") {
		parts := strings.Split(s, "十")
		if len(parts) != 2 {
			return 0, fmt.Errorf("invalid number")
		}
		a, b := 1, 0
		var err error
		if parts[0] != "" {
			a, err = spokenNumber(parts[0])
			if err != nil || a > 9 {
				return 0, fmt.Errorf("invalid number")
			}
		}
		if parts[1] != "" {
			b, err = spokenNumber(parts[1])
			if err != nil || b > 9 {
				return 0, fmt.Errorf("invalid number")
			}
		}
		return a*10 + b, nil
	}
	n := 0
	for _, r := range s {
		d, ok := digits[r]
		if !ok {
			return 0, fmt.Errorf("invalid number")
		}
		n = n*10 + d
	}
	if s == "" {
		return 0, fmt.Errorf("empty number")
	}
	return n, nil
}

// serviceTime parses the caller's words, not an LLM-normalized clock. Ambiguous
// 12-hour clocks without a daypart are refused rather than silently shifted.
func serviceTime(raw string, now time.Time) (string, error) {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if lower == "现在" || lower == "这会" || lower == "这会儿" || lower == "马上" || lower == "now" || lower == "right now" {
		return now.Format("15:04"), nil
	}
	english := englishClock.FindAllStringSubmatch(lower, -1)
	if len(english) > 0 {
		if len(english) != 1 {
			return "", fmt.Errorf("need one local time")
		}
		p := english[0]
		h, _ := strconv.Atoi(p[1])
		m := 0
		if p[2] != "" {
			m, _ = strconv.Atoi(p[2])
		}
		if h < 1 || h > 12 || m > 59 {
			return "", fmt.Errorf("invalid clock")
		}
		if h == 12 {
			h = 0
		}
		if p[3] == "pm" {
			h += 12
		}
		return fmt.Sprintf("%02d:%02d", h, m), nil
	}
	parts := spokenClock.FindAllStringSubmatch(lower, -1)
	if len(parts) != 1 {
		return "", fmt.Errorf("need one unambiguous pickup time")
	}
	p := parts[0]
	h, err := spokenNumber(p[2])
	if err != nil {
		return "", err
	}
	m := 0
	switch p[3] {
	case "半":
		m = 30
	case "一刻":
		m = 15
	case "三刻":
		m = 45
	case "":
	default:
		m, err = spokenNumber(p[3])
		if err != nil {
			return "", err
		}
	}
	daypart := p[1] + p[4]
	if h > 23 || m > 59 {
		return "", fmt.Errorf("invalid clock")
	}
	if strings.Contains(daypart, "下午") || strings.Contains(daypart, "晚上") || strings.Contains(daypart, "夜里") || strings.Contains(daypart, "pm") {
		if h < 12 {
			h += 12
		} else if h == 12 && (strings.Contains(daypart, "晚上") || strings.Contains(daypart, "夜里")) {
			h = 0
		}
	} else if strings.Contains(daypart, "凌晨") || strings.Contains(daypart, "am") {
		if h == 12 {
			h = 0
		}
	} else if strings.Contains(daypart, "中午") {
		if h < 11 {
			return "", fmt.Errorf("ambiguous noon clock")
		}
	} else if daypart == "" && h < 12 && !strings.ContainsAny(p[0], ":：") {
		return "", fmt.Errorf("need morning/afternoon for a 12-hour clock")
	}
	return fmt.Sprintf("%02d:%02d", h, m), nil
}
