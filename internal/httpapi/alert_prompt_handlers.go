// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/rasonyang/ai-native-callcenter/internal/alertprompts"
	"github.com/rasonyang/ai-native-callcenter/internal/api"
)

// ListAlertPrompts lists the files the upgrade-alert switch reads. This is
// filesystem data, not a database table: the alert switch has to keep playing
// prompts while PostgreSQL is down.
func (s *Server) ListAlertPrompts(w http.ResponseWriter, r *http.Request) {
	prompts, err := s.alertPrompts.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternal, "cannot read alert prompts", nil)
		return
	}
	items := make([]api.AlertPrompt, 0, len(prompts))
	for _, p := range prompts {
		items = append(items, api.AlertPrompt{
			Key: p.Key, FileName: p.FileName, SizeBytes: p.SizeBytes,
			UpdatedAt: p.UpdatedAt, SampleRateHz: p.SampleRateHz,
			Channels: p.Channels, IsValid: p.IsValid,
		})
	}
	writeJSON(w, http.StatusOK, api.AlertPromptList{Items: items})
}

// SaveAlertPrompt writes one local WAV atomically. The alert switch sees the
// replacement on its next call; no reload or database write is involved.
func (s *Server) SaveAlertPrompt(w http.ResponseWriter, r *http.Request, key string) {
	if !alertprompts.ValidKey(key) {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"key must be a dialled number or default", map[string]any{"field": "key"})
		return
	}
	var in api.AlertPromptWrite
	if err := decodeAlertPromptJSON(w, r, &in); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationFailed, "invalid alert prompt", nil)
		return
	}
	audio, err := alertprompts.DecodeBase64(in.AudioBase64)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, err.Error(), map[string]any{"field": "audioBase64"})
		return
	}
	prompt, err := s.alertPrompts.Save(key, audio)
	if err != nil {
		if errors.Is(err, alertprompts.ErrValidation) {
			writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, err.Error(), map[string]any{"field": "audioBase64"})
			return
		}
		writeError(w, http.StatusInternalServerError, CodeInternal, "cannot save alert prompt", nil)
		return
	}
	writeJSON(w, http.StatusOK, api.AlertPrompt{
		Key: prompt.Key, FileName: prompt.FileName, SizeBytes: prompt.SizeBytes,
		UpdatedAt: prompt.UpdatedAt, SampleRateHz: prompt.SampleRateHz,
		Channels: prompt.Channels, IsValid: prompt.IsValid,
	})
}

// decodeAlertPromptJSON allows one prompt-sized body while retaining the
// model decoder's strict unknown-field rule.
func decodeAlertPromptJSON(w http.ResponseWriter, r *http.Request, v any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 24<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(v); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != nil && err != io.EOF {
		return err
	}
	return nil
}

func (s *Server) DeleteAlertPrompt(w http.ResponseWriter, r *http.Request, key string) {
	err := s.alertPrompts.Delete(key)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, alertprompts.ErrNotFound):
		writeError(w, http.StatusNotFound, CodeNotFound, "alert prompt not found", nil)
	case errors.Is(err, alertprompts.ErrValidation):
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, err.Error(), map[string]any{"field": "key"})
	default:
		writeError(w, http.StatusInternalServerError, CodeInternal, "cannot delete alert prompt", nil)
	}
}
