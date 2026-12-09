// SPDX-License-Identifier: Apache-2.0

package obs

import (
	"context"
	"log/slog"
	"unicode/utf8"

	"github.com/google/uuid"
)

// ModelContent records complete textual content in bounded UTF-8 parts. It
// receives only content approved by the owning protocol boundary, never audio
// frames or connection headers. It is independent of conversation bookkeeping.
func ModelContent(log *slog.Logger, event, content string, attrs ...slog.Attr) string {
	if !log.Enabled(context.Background(), slog.LevelInfo) {
		return ""
	}
	const partBytes = 16 * 1024
	parts := make([]string, 0, len(content)/partBytes+1)
	for len(content) > partBytes {
		end := partBytes
		for end > 0 && !utf8.RuneStart(content[end]) {
			end--
		}
		parts = append(parts, content[:end])
		content = content[end:]
	}
	parts = append(parts, content)
	contentUUID, err := uuid.NewV7()
	if err != nil {
		log.Warn("could not identify model content", "event", "MODEL_CONTENT_FAILED")
		return ""
	}
	contentID := contentUUID.String()
	fields := append([]slog.Attr(nil), attrs...)
	fields = append(fields, slog.String("event", event), slog.String("contentId", contentID),
		slog.Int("contentParts", len(parts)))
	for index, part := range parts {
		log.LogAttrs(context.Background(), slog.LevelInfo, "model interaction content",
			append(fields, slog.Int("contentPart", index+1), slog.String("content", part))...)
	}
	return contentID
}
