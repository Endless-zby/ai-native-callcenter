// SPDX-License-Identifier: Apache-2.0

package flow

import (
	"log/slog"
	"testing"
)

const blockedOfferZH = "或者我帮您转接人工处理，您看可以吗？"

func blockedMarkerEngine(t *testing.T) *Engine {
	t.Helper()
	spec, err := Load([]byte(callerSpokeFlow))
	if err != nil {
		t.Fatal(err)
	}
	b := spec.Global.BlockedHandling
	b.Announce.ZH = blockedOfferZH
	b.FrustrationMarkers = []string{"烦死了，你", "你他妈到底听不听得懂", "跟你沟通太费劲", "我都烦死了", "我现在真的很烦"}
	b.CorrectionMarkers = []string{"不对", "记错了", "不是这个意思"}
	b.RepeatMarkers = []string{"说了几遍", "我问的是", "怎么还没解决"}
	return NewEngine(spec, LangZH, nil, slog.New(slog.DiscardHandler))
}

func TestBlockedMarkersOfferHelpOnTheFirstQualifyingTurn(t *testing.T) {
	for _, tc := range []struct {
		name  string
		turns []string
	}{
		{"direct insult", []string{"哎呀，你他妈听不懂人话是不是？我只想问早上。"}},
		{"intervening words", []string{"跟你沟通起来怎么这么费劲？"}},
		{"exasperation", []string{"哎，怎么听不懂人话呀，烦死了。"}},
		{"standalone exasperation", []string{"哎呀，烦死了。"}},
		{"disrupted phrase", []string{"你听 不 懂，人话吗？"}},
		{"different preposition", []string{"哎呀，和你沟通起来太费劲了。"}},
		{"consecutive mild complaints", []string{"你没听明白。", "你还是没听懂。"}},
		{"same question after two replies", []string{"早餐有什么吃的？", "早餐都有什么吃的呀？", "你们早餐有什么吃的啊？"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := blockedMarkerEngine(t)
			last := len(tc.turns) - 1
			for i, turn := range tc.turns[:last] {
				if moved, line := e.OnCallerSpoke(turn); moved != "" || line != "" {
					t.Fatalf("premature offer on turn %d: (%q, %q)", i+1, moved, line)
				}
				e.OnBotTurnDone(false, false)
			}
			if moved, line := e.OnCallerSpoke(tc.turns[last]); moved != "support_fallback" || line != blockedOfferZH {
				t.Fatalf("turn %d: got (%q, %q), want fallback and its offer", last+1, moved, line)
			}
			e.OnBotTurnDone(false, false)
			if moved, line := e.OnCallerSpoke("我都烦死了。"); moved != "" || line != "" {
				t.Fatalf("offer repeated in fallback: (%q, %q)", moved, line)
			}
		})
	}
}

func TestBlockedMarkersLeaveOtherRequestsAlone(t *testing.T) {
	for _, tc := range []struct {
		name  string
		turns []string
	}{
		{"different questions", []string{"早餐几点开始？", "早餐在哪里吃？", "早餐有什么吃的？"}},
		{"plate collection", []string{"我要登记车牌。", "贵州的贵，A。", "后面是五五七三。", "对，没错。"}},
		{"separated complaints", []string{"你没听明白。", "我想问早餐。", "你还是没听懂。"}},
		{"reported speech", []string{"我朋友说他跟你沟通太费劲。"}},
		{"quoted insult", []string{"他骂我“你听不懂人话”。"}},
		{"joke", []string{"你听不懂人话，开玩笑的。"}},
		{"negation", []string{"我不是说你听不懂人话。"}},
		{"service request", []string{"房间里的蚊子烦死了，帮我送个蚊香。"}},
		{"emergency", []string{"我都烦死了，我被困在电梯里了。"}},
		{"room change", []string{"我都烦死了，帮我换间房。"}},
		{"complaint", []string{"我都烦死了，我要投诉。"}},
		{"different quantities", []string{"帮我送一瓶水。", "帮我送两瓶水。", "帮我送三瓶水。"}},
		{"habitual profanity", []string{"这他妈早餐几点开始？"}},
		{"already asked for transfer", []string{"我都烦死了，直接给我转人工。"}},
		{"already ending", []string{"我都烦死了，再见。"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := blockedMarkerEngine(t)
			for _, turn := range tc.turns {
				if moved, line := e.OnCallerSpoke(turn); moved != "" || line != "" {
					t.Fatalf("%q: unexpected move (%q, %q)", turn, moved, line)
				}
				e.OnBotTurnDone(false, false)
			}
		})
	}
}

func TestBlockedMarkersOnlyCountAnsweredRequests(t *testing.T) {
	e := blockedMarkerEngine(t)
	const request = "帮我送两条毛巾。"
	for range 3 {
		e.OnCallerSpoke(request)
		e.OnBotTurnDone(false, true)
	}
	for range 3 {
		e.OnCallerSpoke(request)
	}
	e.OnBotTurnDone(false, false)
	e.OnBotTurnDone(false, false) // Unprompted reply.
	if e.NodeID() != "welcome" {
		t.Fatalf("entered %s before a second reply", e.NodeID())
	}
	if moved, _ := e.OnCallerSpoke(request); moved != "" {
		t.Fatalf("counted a fragment, interruption or reprompt: %q", moved)
	}
	e.OnBotTurnDone(false, false)
	if moved, _ := e.OnCallerSpoke(request); moved != "support_fallback" {
		t.Fatalf("after two replies: got %q", moved)
	}
}

func TestBlockedMarkersRestartAfterToolProgress(t *testing.T) {
	e := blockedMarkerEngine(t)
	const question = "早餐有什么吃的？"
	e.OnCallerSpoke(question)
	e.OnBotTurnDone(false, false)
	e.OnCallerSpoke(question)
	e.OnToolResult("lookup_menu", nil, map[string]any{"ok": true})
	e.OnBotTurnDone(true, false)
	e.OnBotTurnDone(false, false)
	for range 2 {
		if moved, line := e.OnCallerSpoke(question); moved != "" || line != "" {
			t.Fatalf("counted questions before tool progress: (%q, %q)", moved, line)
		}
		e.OnBotTurnDone(false, false)
	}
	if moved, _ := e.OnCallerSpoke(question); moved != "support_fallback" {
		t.Fatalf("third question after progress: got %q, want support_fallback", moved)
	}
}

func TestBlockedMarkersRequireOptIn(t *testing.T) {
	e := testEngine(t, LangZH)
	for range 3 {
		if moved, line := e.OnCallerSpoke("跟你沟通起来怎么这么费劲？"); moved != "" || line != "" {
			t.Fatalf("unexpected move without blockedHandling: (%q, %q)", moved, line)
		}
		e.OnBotTurnDone(false, false)
	}
	english := callerSpokeEngine(t)
	for range 3 {
		if moved, _ := english.OnCallerSpoke("你听不懂人话？早餐有什么吃的？"); moved != "" {
			t.Fatalf("Chinese heuristics applied to English-only markers: %q", moved)
		}
		english.OnBotTurnDone(false, false)
	}
}
