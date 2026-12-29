// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/callchainmonitor"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

func (s *Server) ListCallChainMonitorTasks(w http.ResponseWriter, r *http.Request) {
	if !s.hasCallChainMonitors(w) {
		return
	}
	rows, err := s.callChainMonitors.List(r.Context())
	if err != nil {
		writeCallChainMonitorError(w, err)
		return
	}
	items := make([]api.CallChainMonitorTask, 0, len(rows))
	for _, row := range rows {
		items = append(items, apiCallChainMonitorTask(row))
	}
	channels := s.callChainMonitors.Channels()
	available := make([]api.CallChainMonitorChannel, 0, len(channels))
	for _, channel := range channels {
		available = append(available, api.CallChainMonitorChannel(channel))
	}
	writeJSON(w, http.StatusOK, api.CallChainMonitorTaskList{
		Items: items, AvailableChannels: available,
		AvailableAnomalyCodes: s.callChainMonitors.AnomalyCodes(),
	})
}

func (s *Server) CreateCallChainMonitorTask(w http.ResponseWriter, r *http.Request) {
	if !s.hasCallChainMonitors(w) {
		return
	}
	task, ok := decodeCallChainMonitorTask(w, r)
	if !ok {
		return
	}
	created, err := s.callChainMonitors.Create(r.Context(), task)
	if err != nil {
		writeCallChainMonitorError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, apiCallChainMonitorTask(created))
}

func (s *Server) UpdateCallChainMonitorTask(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.hasCallChainMonitors(w) {
		return
	}
	task, ok := decodeCallChainMonitorTask(w, r)
	if !ok {
		return
	}
	task.ID = id
	updated, err := s.callChainMonitors.Update(r.Context(), task)
	if err != nil {
		writeCallChainMonitorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, apiCallChainMonitorTask(updated))
}

func (s *Server) DeleteCallChainMonitorTask(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.hasCallChainMonitors(w) {
		return
	}
	if err := s.callChainMonitors.Delete(r.Context(), id); err != nil {
		writeCallChainMonitorError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ListCallChainMonitorDeliveries(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.hasCallChainMonitors(w) {
		return
	}
	deliveries, err := s.callChainMonitors.Deliveries(r.Context(), id)
	if err != nil {
		writeCallChainMonitorError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, apiCallChainMonitorDeliveries(deliveries))
}

func (s *Server) TestCallChainMonitorNotification(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.hasCallChainMonitors(w) {
		return
	}
	deliveries, err := s.callChainMonitors.Test(r.Context(), id)
	if err != nil {
		writeCallChainMonitorError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, apiCallChainMonitorDeliveries(deliveries))
}

func (s *Server) hasCallChainMonitors(w http.ResponseWriter) bool {
	if s.callChainMonitors != nil {
		return true
	}
	writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "call-chain monitors are unavailable", nil)
	return false
}

func decodeCallChainMonitorTask(w http.ResponseWriter, r *http.Request) (callchainmonitor.Task, bool) {
	var body api.CallChainMonitorTaskWrite
	if !decode(w, r, &body) {
		return callchainmonitor.Task{}, false
	}
	task := callchainmonitor.Task{
		Name:            body.Name,
		IsEnabled:       body.IsEnabled != nil && *body.IsEnabled,
		ScanIntervalSec: callChainMonitorInt(body.ScanIntervalSec),
	}
	for _, channel := range body.Channels {
		task.Channels = append(task.Channels, callchainmonitor.Channel(channel))
	}
	if body.AnomalyCodes != nil {
		task.AnomalyCodes = append([]string(nil), (*body.AnomalyCodes)...)
	}
	if body.SMSRecipients != nil {
		task.SMSRecipients = append([]string(nil), (*body.SMSRecipients)...)
	}
	if body.DSHRecipients != nil {
		task.DSHRecipients = append([]string(nil), (*body.DSHRecipients)...)
	}
	if body.DSHNotification != nil {
		task.DSHNotification = tasknotify.DSHNotification{
			TargetType:  tasknotify.DSHTarget(body.DSHNotification.TargetType),
			ChannelCode: body.DSHNotification.ChannelCode,
		}
	}
	return task, true
}

func apiCallChainMonitorTask(task callchainmonitor.Task) api.CallChainMonitorTask {
	channels := make([]api.CallChainMonitorChannel, 0, len(task.Channels))
	for _, channel := range task.Channels {
		channels = append(channels, api.CallChainMonitorChannel(channel))
	}
	out := api.CallChainMonitorTask{
		TaskID: task.ID, Name: task.Name, Status: api.CallChainMonitorTaskStatus(task.Status),
		IsEnabled: task.IsEnabled, ScanIntervalSec: task.ScanIntervalSec, Channels: channels,
		AnomalyCodes:  append([]string{}, task.AnomalyCodes...),
		SMSRecipients: append([]string{}, task.SMSRecipients...),
		DSHRecipients: append([]string{}, task.DSHRecipients...),
		LastScannedAt: task.LastScannedAt,
	}
	if task.DSHNotification.TargetType != "" || task.DSHNotification.ChannelCode != "" {
		out.DSHNotification = &api.CallChainMonitorDSHNotification{
			TargetType:  api.CallChainMonitorDSHNotificationTargetType(task.DSHNotification.TargetType),
			ChannelCode: task.DSHNotification.ChannelCode,
		}
	}
	return out
}

func apiCallChainMonitorDeliveries(deliveries []callchainmonitor.Delivery) api.CallChainMonitorDeliveryList {
	items := make([]api.CallChainMonitorDelivery, 0, len(deliveries))
	for _, delivery := range deliveries {
		row := api.CallChainMonitorDelivery{
			DeliveryID: delivery.ID, Channel: api.CallChainMonitorChannel(delivery.Channel),
			Recipient: delivery.Recipient, IsTest: delivery.IsTest,
			Status: api.CallChainMonitorDeliveryStatus(delivery.Status), Attempts: delivery.Attempts,
			CreatedAt: delivery.CreatedAt, UpdatedAt: delivery.UpdatedAt,
		}
		if delivery.ProviderMessageID != "" {
			row.ProviderMessageID = &delivery.ProviderMessageID
		}
		if delivery.LastError != "" {
			row.LastError = &delivery.LastError
		}
		if delivery.CallID != uuid.Nil {
			row.CallID = &delivery.CallID
			row.FromNumber = &delivery.FromNumber
			row.ToNumber = &delivery.ToNumber
			row.AnomalySeverity = &delivery.AnomalySeverity
			row.AnomalyCode = &delivery.AnomalyCode
			row.AnomalyTitle = &delivery.AnomalyTitle
			row.AnomalySummary = &delivery.AnomalySummary
			row.AnomalyOccurredAt = delivery.AnomalyOccurredAt
		}
		items = append(items, row)
	}
	return api.CallChainMonitorDeliveryList{Items: items}
}

func callChainMonitorInt(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

func writeCallChainMonitorError(w http.ResponseWriter, err error) {
	var invalid *callchainmonitor.ValidationError
	switch {
	case errors.As(err, &invalid):
		writeError(w, http.StatusBadRequest, CodeValidationFailed, "invalid call-chain monitor", map[string]any{
			"field": invalid.Field, "rule": invalid.Rule,
		})
	case errors.Is(err, callchainmonitor.ErrNotFound):
		writeError(w, http.StatusNotFound, CodeNotFound, "no such call-chain monitor", nil)
	case errors.Is(err, callchainmonitor.ErrRateLimited):
		writeError(w, http.StatusTooManyRequests, CodeRateLimited, "a test was recently requested", nil)
	case errors.Is(err, callchainmonitor.ErrConflict):
		writeError(w, http.StatusConflict, CodeConflict, "call-chain monitor changed", nil)
	default:
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "call-chain monitor storage unavailable", nil)
	}
}
