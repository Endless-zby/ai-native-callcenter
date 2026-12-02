// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"testing"
	"time"
)

// The opening line's per-response instructions override stands in for the
// standing instructions for the rest of the session on qwen, so every caller
// turn was answered with the opening line again. The client sends the standing
// instructions back once the response that carried the override ends.
//
// Measured on call 01a236c3-55ed-7a59-af4e-2106d1f570ee: the greeting was said,
// its direction item was taken out of the conversation, and the next five
// caller turns were all answered with the greeting.
func TestQwenRestoresTheStandingInstructionsAfterTheOpeningLine(t *testing.T) {
	f, session, _ := startOpeningCall(t, QwenProfile(), openingLine)

	openResponse(t, f, session)
	endResponse(t, f, session, statusCompleted)

	updates := f.awaitMessages("session.update", 2)
	restored, _ := updates[len(updates)-1]["session"].(map[string]any)
	if got, want := restored["instructions"], basicConfig().Instructions; got != want {
		t.Fatalf("restored instructions = %v, want %q", got, want)
	}
}

// The same opening on a profile whose override applies to its own response
// only must not send a second session.update.
func TestOtherProfilesDoNotRestoreAfterTheOpeningLine(t *testing.T) {
	f, session, _ := startOpeningCall(t, OpenAIProfile(), openingLine)

	openResponse(t, f, session)
	endResponse(t, f, session, statusCompleted)

	f.awaitMessages("session.update", 1)
	time.Sleep(150 * time.Millisecond)
	if got := len(f.messagesOfType("session.update")); got != 1 {
		t.Fatalf("the client sent %d session.update messages, want 1", got)
	}
}
