// SPDX-License-Identifier: Apache-2.0

package flow

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Only completed replies advance a streak. Multiple transcript fragments,
// an interrupted answer or a silence reprompt must not count as exchanges.
type blockedProgress struct {
	replies, corrections int
	mild                 bool
	request              string
	sameReplies          int
	pendingMild          bool
	pendingRequest       string
}

func (p *blockedProgress) replied() {
	p.replies++
	p.mild = p.pendingMild
	if p.pendingRequest != p.request || p.request == "" {
		p.sameReplies = 0
	}
	p.request = p.pendingRequest
	if p.request != "" {
		p.sameReplies++
	}
	p.pendingMild, p.pendingRequest = false, ""
}

// Keep the configured literal signals, including non-Chinese ones. Enable
// Chinese variants only for categories the flow author opted into in Chinese.
func (p *blockedProgress) observe(b *BlockedHandling, transcript string) string {
	lower := strings.ToLower(transcript)
	p.pendingMild, p.pendingRequest = false, ""
	withFrustration := hasChineseMarker(b.FrustrationMarkers)
	withRepetition := hasChineseMarker(b.RepeatMarkers)
	if hasHan(lower) && (withFrustration || withRepetition || hasChineseMarker(b.CorrectionMarkers)) {
		text := compactSpeech(lower)
		if leaveToExistingFlow(text) {
			*p = blockedProgress{}
			return ""
		}
		if withFrustration {
			if strongFrustration(text) {
				return "frustration_phrase"
			}
			p.pendingMild = mildComplaint.MatchString(text)
			if p.pendingMild && p.mild {
				return "consecutive_complaints"
			}
		}
		if withRepetition {
			p.pendingRequest = requestKey(text)
		}
	}
	if containsAny(lower, b.FrustrationMarkers) {
		return "frustration_marker"
	}
	if containsAny(lower, b.CorrectionMarkers) {
		p.corrections++
	} else {
		p.corrections = 0
	}
	correctionLimit := b.CorrectionLimit
	if correctionLimit <= 0 {
		correctionLimit = 2
	}
	if p.corrections >= correctionLimit {
		return "repeated_corrections"
	}
	limit := b.StalledReplyLimit
	if limit <= 0 {
		limit = 2
	}
	if p.replies >= limit && containsAny(lower, b.RepeatMarkers) {
		return "repeat_marker"
	}
	if p.sameReplies >= limit && p.pendingRequest != "" && p.request == p.pendingRequest {
		return "repeated_request"
	}
	return ""
}

func hasHan(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) })
}

func hasChineseMarker(markers []string) bool {
	for _, marker := range markers {
		if hasHan(marker) {
			return true
		}
	}
	return false
}

func compactSpeech(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			return -1
		}
		return r
	}, s)
}

var (
	transferRequest  = regexp.MustCompile(`(转接?|接通|找|叫|我要|让)(一下|给我|给|到|一个|个|位)?(真人|人工|前台|客服)`)
	transferRefusal  = regexp.MustCompile(`(不想|不要|不用|不需要|别|不)(再|给我|帮我)?(转|找|叫|接通)`)
	attributedSpeech = regexp.MustCompile(`(朋友|同事|别人|有人|客人|家人|他|她|他们|她们)(刚才|一直|跟我|对我)?(说|觉得|抱怨|告诉我|骂我)`)
	deniedComplaint  = regexp.MustCompile(`(不是说|并不|没有说|我没说|没觉得|不觉得|不是我|没有觉得|并没有).{0,10}(烦|听不懂|费劲|累|生气|不耐烦)|沟通.{0,6}(不费劲|不累|不难)`)
	endingCall       = regexp.MustCompile(`(再见|拜拜|挂了|挂吧|挂电话|结束通话)[啊吧啦了哈]*$`)
)

// Let the existing transfer, safety and closing paths decide these turns.
// In particular, declining a transfer is not a request for one.
func leaveToExistingFlow(text string) bool {
	if transferRequest.MatchString(text) && !transferRefusal.MatchString(text) {
		return true
	}
	return endingCall.MatchString(text) || attributedSpeech.MatchString(text) || deniedComplaint.MatchString(text) ||
		containsAny(text, []string{
			"开玩笑", "逗你的", "打个比方", "举个例子",
			"要投诉", "想投诉", "投诉你", "换房", "换个房", "换间房", "送到隔壁", "送到别的房间",
			"救命", "救护车", "着火", "报警", "紧急情况", "被困", "漏水", "门锁坏",
		})
}

var (
	exasperation            = regexp.MustCompile(`^(哎呀?|唉|啊|真是|我|都|真的|快){0,5}烦死(我)?[了啦啊呀]*$`)
	communicationDifficulty = regexp.MustCompile(`(跟你|和你|与你|给你|你这).{0,5}(沟通|交流|说话|解释).{0,8}(费劲|费力|太累|真累|很累|这么累|好难|这么难)`)
	mildComplaint           = regexp.MustCompile(`你(们)?(又|还是|还|根本|怎么|一直|完全){0,3}(没听懂|没听明白|没理解|没弄明白|没回答|答非所问|没说清楚|没解决|听不明白|听不懂)|别再问了|别再让我重复|答非所问`)
)

func strongFrustration(text string) bool {
	// Annoyance at a noisy room, for example, is still a service request.
	return containsAny(text, []string{"听不懂人话", "听不明白人话", "不想再重复", "不想再说一遍"}) ||
		communicationDifficulty.MatchString(text) || exasperation.MatchString(text) ||
		(strings.Contains(text, "烦死") && containsAny(text, []string{"啰嗦", "啰里啰嗦", "啰哩啰嗦", "啰唆", "你问", "你说", "你这都", "反复说"}))
}

// Compare the entire request, not its topic: asking when, where and what
// about the same service is normal progress. Keep quantities and qualifiers.
var requestFiller = strings.NewReplacer("都有什么", "有什么", "早晨", "早上")

func requestKey(text string) string {
	for _, prefix := range []string{"麻烦", "请问", "我想问", "我问", "一下", "你们", "你"} {
		text = strings.TrimPrefix(text, prefix)
	}
	text = strings.TrimRight(text, "呢啊呀嘛吧啦哦呗")
	if utf8.RuneCountInString(text) < 4 || !containsAny(text, []string{
		"什么", "哪些", "怎么", "哪里", "在哪", "几点", "多久", "多少", "有没有", "能不能",
		"帮我", "给我送", "我要", "我需要",
	}) {
		return ""
	}
	return requestFiller.Replace(text)
}
