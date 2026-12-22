// SPDX-License-Identifier: Apache-2.0

package flow

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/rasonyang/ai-native-callcenter/internal/amap"
)

func (b *Backend) callAMap(ctx context.Context, log *slog.Logger, tool Tool, args map[string]any) (Result, error) {
	if log == nil {
		log = b.log
	}
	if tool.AMap == nil {
		return Failed("Map configuration is missing.", ""), nil
	}
	var query amap.Query
	payload, err := json.Marshal(args)
	if err != nil || json.Unmarshal(payload, &query) != nil {
		return Failed("Invalid map query arguments.", ""), nil
	}
	key, _ := b.secrets(SecretEnv(tool.AMap.KeySecret))
	client := amap.Client{HTTP: b.client, Key: key}
	if b.isBasePinned && b.base != nil {
		client.Base = b.base.String()
	}
	started := time.Now()
	answer := client.Query(ctx, *tool.AMap, query)
	log.Info("map tool completed", "tool", tool.Name(), "action", query.Action, "mode", query.Mode, "status", answer.Status, "errorCode", answer.ErrorCode, "elapsedMs", time.Since(started).Milliseconds())
	return Result{IsOK: answer.Status != "UNAVAILABLE" && answer.Status != "INVALID_ARGUMENT", Fields: map[string]any{"status": answer.Status}, ModelOnly: map[string]any{"map": answer}}, nil
}
