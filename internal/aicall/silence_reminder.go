// SPDX-License-Identifier: Apache-2.0

package aicall

import (
	"math/rand/v2"
	"strings"
	"unicode"

	"github.com/rasonyang/ai-native-callcenter/internal/flow"
	"github.com/rasonyang/ai-native-callcenter/internal/provider"
)

// silenceReminderState belongs to drive, like claimWatch. Selection never
// changes the engine's silence count, timers, closing rules or tool recovery.
type silenceReminderState struct {
	lastTurn int
	lastText string
	lastLine string
	uses     map[string]int
}

type silenceReminder struct {
	scene   string
	variant int
	line    string
}

func (s *silenceReminderState) observeBot(turn int, text string) {
	if turn < s.lastTurn || strings.TrimSpace(text) == "" {
		return
	}
	s.lastTurn, s.lastText = turn, text
}

// next uses only the bot's own last words. An unclear context gets a neutral
// invitation, never a guessed business question or a new request for consent.
func (s *silenceReminderState) next(lang string, count int, isAnythingElse bool) silenceReminder {
	scene := "GENERAL"
	switch {
	case count > 1 || askedForAnythingElse(s.lastText):
		scene = "CONTINUE"
	case isAnythingElse:
		scene = "AFTER_ANSWER"
	case endsInQuestion(s.lastText):
		scene = "AWAITING_REPLY"
	case s.lastText != "":
		scene = "AFTER_ANSWER"
	}
	lines := silenceReminderLines(lang, scene)
	if s.uses == nil {
		s.uses = make(map[string]int)
	}
	// Randomize ties across calls; within a call prefer the least-used line.
	// Exclude the last selection and anything already in the last bot reply.
	chosen, fewest := -1, int(^uint(0)>>1)
	last := normalizedReminder(s.lastText)
	for _, i := range rand.Perm(len(lines)) {
		line := lines[i]
		if line == s.lastLine || strings.Contains(last, normalizedReminder(line)) {
			continue
		}
		if n := s.uses[line]; n < fewest {
			chosen, fewest = i, n
		}
	}
	// A long composite answer may contain every candidate. A neutral pool
	// avoids replaying that answer; it never adds another model request.
	if chosen < 0 {
		scene, lines = "CONTINUE", silenceReminderLines(lang, "CONTINUE")
		for i, line := range lines {
			if line != s.lastLine && (chosen < 0 || s.uses[line] < s.uses[lines[chosen]]) {
				chosen = i
			}
		}
	}
	line := lines[chosen]
	s.uses[line]++
	s.lastLine = line
	return silenceReminder{scene: scene, variant: chosen + 1, line: line}
}

func silenceReminderLines(lang, scene string) []string {
	if lang == flow.LangZH {
		switch scene {
		case "AFTER_ANSWER":
			return []string{"您还有想了解的吗？", "还有什么想问的，您可以直接说。", "您这边还有其他需要吗？", "还有什么可以帮您的吗？"}
		case "AWAITING_REPLY", "GENERAL":
			return []string{"您可以接着说，我在听。", "您方便的话，可以继续告诉我。", "我在听，您接着说就行。", "您想好后告诉我就行。"}
		default:
			return []string{"暂时没有听到您的回复，您可以直接跟我说。", "我还在听，您有需要可以直接说。", "您可以继续说，我这边听着。", "如果还有需要，您接着说就行。"}
		}
	}
	switch scene {
	case "AFTER_ANSWER":
		return []string{"Is there anything else you would like to know?", "Feel free to tell me if you have another question.", "Is there anything else you need?", "What else can I help you with?"}
	case "AWAITING_REPLY", "GENERAL":
		return []string{"Go ahead, I'm listening.", "You can carry on whenever you're ready.", "I'm listening, please go ahead.", "Let me know when you've decided."}
	default:
		return []string{"I haven't heard your reply yet; you can speak to me directly.", "I'm still listening if you need anything.", "You can carry on, I'm listening here.", "If you need anything else, please go ahead."}
	}
}

func askedForAnythingElse(text string) bool {
	text = strings.ToLower(text)
	return strings.Contains(text, "anything else") || strings.Contains(text, "another question") ||
		strings.Contains(text, "what else") || strings.Contains(text, "还有") &&
		(strings.Contains(text, "需要") || strings.Contains(text, "帮") ||
			strings.Contains(text, "了解") || strings.Contains(text, "想问"))
}

func normalizedReminder(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, text)
}

func silenceReminderCue(lang, line string) string {
	if lang == flow.LangZH {
		return "（来电者一直没有说话。这是系统静默提醒，不是客人的新需求。" +
			"若上一轮已经道别，按原结束规则处理；否则只说下方指定短句，不重复之前的业务问题或答复，" +
			"不补充问候、询问、承诺或告别，不因沉默登记、查询、预约或转接，不改变等待和结束条件。）\n" +
			provider.SayExactly(line, lang)
	}
	return "(The caller has been silent. This is a system reminder, not a new caller request. " +
		"If your last turn already said goodbye, follow the existing ending rules. Otherwise say only the line below. " +
		"Do not repeat the business question or answer, add greetings, questions, promises or goodbyes, " +
		"register, look up, book or transfer because of silence, or change the waiting or closing conditions.)\n" +
		provider.SayExactly(line, lang)
}
