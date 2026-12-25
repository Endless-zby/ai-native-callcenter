// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"errors"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/scheduledtask"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

func (s *Server) ListScheduledTasks(w http.ResponseWriter, r *http.Request) {
	if !s.hasScheduledTasks(w) {
		return
	}
	rows, err := s.scheduledTasks.List(r.Context())
	if err != nil {
		writeScheduledTaskError(w, err)
		return
	}
	items := make([]api.ScheduledTask, 0, len(rows))
	for _, row := range rows {
		items = append(items, apiScheduledTask(row))
	}
	channels := s.scheduledTasks.Channels()
	available := make([]api.ScheduledTaskChannel, 0, len(channels))
	for _, channel := range channels {
		available = append(available, api.ScheduledTaskChannel(channel))
	}
	writeJSON(w, http.StatusOK, api.ScheduledTaskList{Items: items, AvailableChannels: available})
}

func (s *Server) CreateScheduledTask(w http.ResponseWriter, r *http.Request) {
	if !s.hasScheduledTasks(w) {
		return
	}
	task, ok := decodeScheduledTask(w, r)
	if !ok {
		return
	}
	created, err := s.scheduledTasks.Create(r.Context(), task)
	if err != nil {
		writeScheduledTaskError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, apiScheduledTask(created))
}

func (s *Server) UpdateScheduledTask(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.hasScheduledTasks(w) {
		return
	}
	task, ok := decodeScheduledTask(w, r)
	if !ok {
		return
	}
	task.ID = id
	updated, err := s.scheduledTasks.Update(r.Context(), task)
	if err != nil {
		writeScheduledTaskError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, apiScheduledTask(updated))
}

func (s *Server) DeleteScheduledTask(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.hasScheduledTasks(w) {
		return
	}
	if err := s.scheduledTasks.Delete(r.Context(), id); err != nil {
		writeScheduledTaskError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) ListScheduledTaskDeliveries(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.hasScheduledTasks(w) {
		return
	}
	deliveries, err := s.scheduledTasks.Deliveries(r.Context(), id)
	if err != nil {
		writeScheduledTaskError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, apiScheduledTaskDeliveries(deliveries))
}

func (s *Server) TestScheduledTaskNotification(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	if !s.hasScheduledTasks(w) {
		return
	}
	deliveries, err := s.scheduledTasks.Test(r.Context(), id)
	if err != nil {
		writeScheduledTaskError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, apiScheduledTaskDeliveries(deliveries))
}

func (s *Server) hasScheduledTasks(w http.ResponseWriter) bool {
	if s.scheduledTasks != nil {
		return true
	}
	writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "scheduled tasks are unavailable", nil)
	return false
}

func decodeScheduledTask(w http.ResponseWriter, r *http.Request) (scheduledtask.Task, bool) {
	var body api.ScheduledTaskWrite
	if !decode(w, r, &body) {
		return scheduledtask.Task{}, false
	}
	taskType := scheduledtask.TaskType("")
	switch body.Type {
	case api.ScheduledTaskTypeBOTQUEUEUNAVAILABLE:
		taskType = scheduledtask.TypeBotQueueUnavailable
	case api.ScheduledTaskTypeCALLCHAINMONITOR:
		taskType = scheduledtask.TypeCallChainMonitor
	default:
		writeScheduledTaskError(w, &scheduledtask.ValidationError{Field: "type", Rule: "INVALID_TYPE"})
		return scheduledtask.Task{}, false
	}
	task := scheduledtask.Task{
		Name: body.Name, Type: taskType,
		Channel: scheduledtask.Channel(body.Channel), Recipients: body.Recipients,
		IsEnabled: body.IsEnabled != nil && *body.IsEnabled, ThresholdSec: scheduledtask.DefaultThresholdSec,
	}
	if task.Type == scheduledtask.TypeBotQueueUnavailable {
		if body.FlowID != nil {
			task.FlowID = *body.FlowID
		} else if body.DIDID != nil {
			task.DIDID = *body.DIDID
		} else {
			writeScheduledTaskError(w, &scheduledtask.ValidationError{Field: "flowId", Rule: "BOT_REQUIRED"})
			return scheduledtask.Task{}, false
		}
		if body.QueueID != nil {
			if *body.QueueID == uuid.Nil {
				writeScheduledTaskError(w, &scheduledtask.ValidationError{Field: "queueId", Rule: "FALLBACK_QUEUE_MISMATCH"})
				return scheduledtask.Task{}, false
			}
			task.QueueID = *body.QueueID
		}
	}
	if body.ThresholdSec != nil {
		task.ThresholdSec = *body.ThresholdSec
	}
	if body.ScanIntervalSec != nil {
		task.ScanIntervalSec = *body.ScanIntervalSec
	}
	if body.Channels != nil {
		task.Channels = make([]scheduledtask.Channel, 0, len(*body.Channels))
		for _, channel := range *body.Channels {
			task.Channels = append(task.Channels, scheduledtask.Channel(channel))
		}
	}
	if body.DSHRecipients != nil {
		task.DSHRecipients = append([]string(nil), (*body.DSHRecipients)...)
	}
	if body.SMSContent != nil {
		task.SMSContent = *body.SMSContent
	}
	if body.DSHNotification != nil {
		if !body.DSHNotification.TargetType.Valid() {
			writeScheduledTaskError(w, &scheduledtask.ValidationError{Field: "dshNotification", Rule: "INVALID_DSH_NOTIFICATION"})
			return scheduledtask.Task{}, false
		}
		task.DSHNotification.TargetType = tasknotify.DSHTarget(body.DSHNotification.TargetType)
		if body.DSHNotification.ChannelCode != nil {
			task.DSHNotification.ChannelCode = *body.DSHNotification.ChannelCode
		}
		if body.DSHNotification.Title != nil {
			task.DSHNotification.Title = *body.DSHNotification.Title
		}
		if body.DSHNotification.Text != nil {
			task.DSHNotification.Text = *body.DSHNotification.Text
		}
	}
	if body.Window != nil {
		task.Window = &scheduledtask.Window{
			Timezone: body.Window.Timezone, StartTime: body.Window.StartTime, EndTime: body.Window.EndTime,
		}
	}
	return task, true
}

func apiScheduledTask(task scheduledtask.Task) api.ScheduledTask {
	taskType := api.ScheduledTaskTypeBOTQUEUEUNAVAILABLE
	if task.Type == scheduledtask.TypeCallChainMonitor {
		taskType = api.ScheduledTaskTypeCALLCHAINMONITOR
	}
	channels := make([]api.ScheduledTaskChannel, 0, len(task.Channels))
	for _, channel := range task.Channels {
		channels = append(channels, api.ScheduledTaskChannel(channel))
	}
	if len(channels) == 0 {
		channels = []api.ScheduledTaskChannel{api.ScheduledTaskChannel(task.Channel)}
	}
	dshRecipients := append([]string{}, task.DSHRecipients...)
	out := api.ScheduledTask{
		TaskID: task.ID, Type: taskType, Name: task.Name,
		QueueIDs: task.QueueIDs, IsEnabled: task.IsEnabled,
		Channel: api.ScheduledTaskChannel(task.Channel), Channels: channels,
		Recipients: task.Recipients, DSHRecipients: &dshRecipients,
		Status: api.ScheduledTaskStatus(task.Status), AvailableAgentCount: task.AvailableAgentCount,
		LastCheckedAt: task.LastCheckedAt, UnavailableSinceAt: task.UnavailableSinceAt,
	}
	if out.QueueIDs == nil {
		out.QueueIDs = []uuid.UUID{}
	}
	if task.Type != scheduledtask.TypeCallChainMonitor {
		out.QueueID = &task.QueueID
		out.ThresholdSec = &task.ThresholdSec
	} else if task.ScanIntervalSec > 0 {
		out.ScanIntervalSec = &task.ScanIntervalSec
	}
	if task.FlowID != uuid.Nil {
		out.FlowID = &task.FlowID
	}
	if task.DIDID != uuid.Nil {
		out.DIDID = &task.DIDID
	}
	if task.SMSContent != "" {
		out.SMSContent = &task.SMSContent
	}
	if task.Channel == scheduledtask.ChannelDSHWorkbench ||
		task.Type == scheduledtask.TypeCallChainMonitor && slices.Contains(task.Channels, scheduledtask.ChannelDSHWorkbench) {
		out.DSHNotification = &api.ScheduledTaskDSHNotification{
			TargetType: api.ScheduledTaskDSHNotificationTargetType(task.DSHNotification.TargetType),
		}
		if task.DSHNotification.ChannelCode != "" {
			out.DSHNotification.ChannelCode = &task.DSHNotification.ChannelCode
		}
		if task.DSHNotification.TargetType == "" {
			out.DSHNotification.TargetType = api.ScheduledTaskDSHNotificationTargetTypeUSER
		}
		if task.DSHNotification.Title != "" {
			out.DSHNotification.Title = &task.DSHNotification.Title
		}
		if task.DSHNotification.Text != "" {
			out.DSHNotification.Text = &task.DSHNotification.Text
		}
	}
	if task.Window != nil {
		out.Window = &api.ScheduledTaskWindow{
			Timezone: task.Window.Timezone, StartTime: task.Window.StartTime, EndTime: task.Window.EndTime,
		}
	}
	return out
}

func apiScheduledTaskDeliveries(deliveries []scheduledtask.Delivery) api.ScheduledTaskDeliveryList {
	items := make([]api.ScheduledTaskDelivery, 0, len(deliveries))
	for _, delivery := range deliveries {
		row := api.ScheduledTaskDelivery{
			DeliveryID: delivery.ID, Channel: api.ScheduledTaskChannel(delivery.Channel),
			Recipient: delivery.Recipient, IsTest: delivery.IsTest, Attempts: delivery.Attempts,
			Status: api.ScheduledTaskDeliveryStatus(delivery.Status), CreatedAt: delivery.CreatedAt, UpdatedAt: delivery.UpdatedAt,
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
	return api.ScheduledTaskDeliveryList{Items: items}
}

func writeScheduledTaskError(w http.ResponseWriter, err error) {
	var invalid *scheduledtask.ValidationError
	switch {
	case errors.As(err, &invalid):
		writeError(w, http.StatusBadRequest, CodeValidationFailed, "invalid scheduled task", map[string]any{
			"field": invalid.Field, "rule": invalid.Rule,
		})
	case errors.Is(err, scheduledtask.ErrNotFound):
		writeError(w, http.StatusNotFound, CodeNotFound, "no such scheduled task", nil)
	case errors.Is(err, scheduledtask.ErrRateLimited):
		writeError(w, http.StatusTooManyRequests, CodeRateLimited, "a test was recently requested", nil)
	case errors.Is(err, scheduledtask.ErrConflict):
		writeError(w, http.StatusConflict, CodeConflict, "scheduled task changed", nil)
	default:
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "scheduled task storage unavailable", nil)
	}
}
