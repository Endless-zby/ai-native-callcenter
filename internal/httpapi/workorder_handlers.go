// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

var workOrderCategories = map[api.WorkOrderCategory]bool{
	api.WorkOrderCategoryDELIVERY:       true,
	api.WorkOrderCategoryROOMSERVICE:    true,
	api.WorkOrderCategoryFACILITYREPAIR: true,
	api.WorkOrderCategoryCOMPLAINT:      true,
	api.WorkOrderCategoryBOOKINGINQUIRY: true,
	api.WorkOrderCategoryOTHER:          true,
}

var workOrderTaskStatuses = map[api.WorkOrderTaskStatus]bool{
	api.WorkOrderTaskStatusPENDINGRECEIPT: true,
	api.WorkOrderTaskStatusINPROGRESS:     true,
	api.WorkOrderTaskStatusDONE:           true,
	api.WorkOrderTaskStatusEXCEPTION:      true,
}

// ListWorkOrders pages work orders reconstructed from finished calls.
func (s *Server) ListWorkOrders(w http.ResponseWriter, r *http.Request, params api.ListWorkOrdersParams) {
	category, taskStatus := "", ""
	if params.Category != nil {
		if !workOrderCategories[*params.Category] {
			writeError(w, http.StatusBadRequest, CodeValidationFailed, "unknown work order category", nil)
			return
		}
		category = string(*params.Category)
	}
	if params.TaskStatus != nil {
		if !workOrderTaskStatuses[*params.TaskStatus] {
			writeError(w, http.StatusBadRequest, CodeValidationFailed, "unknown work order task status", nil)
			return
		}
		taskStatus = string(*params.TaskStatus)
	}
	rows, total, err := s.ledger.ListWorkOrders(r.Context(), category, taskStatus,
		intOr(params.Limit, 50), intOr(params.Offset, 0))
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeStorageDown, "cannot list work orders", nil)
		return
	}
	items := make([]api.WorkOrder, 0, len(rows))
	for _, row := range rows {
		items = append(items, workOrderOf(row))
	}
	writeJSON(w, http.StatusOK, api.WorkOrderList{Items: items, Total: int(total)})
}

func workOrderOf(row store.WorkOrder) api.WorkOrder {
	out := api.WorkOrder{
		ID: row.ID, CallID: row.CallID, QueueID: row.QueueID,
		PhoneNumber: row.PhoneNumber, Message: row.Message,
		Category: api.WorkOrderCategory(row.Category),
		Status:   row.Status, TaskStatus: api.WorkOrderTaskStatus(row.TaskStatus),
		CreatedAt: row.CreatedAt, HandledBy: row.HandledBy, HandledAt: row.HandledAt,
		LastAttemptCallID: row.LastAttemptCallID, LastAttemptAt: row.LastAttemptAt,
		LastAttemptStatus: row.LastAttemptStatus,
	}
	if row.RobotDeliveryStatus != nil {
		status := api.WorkOrderRobotDeliveryStatus(*row.RobotDeliveryStatus)
		out.RobotDeliveryStatus = &status
	}
	return out
}

// SetWorkOrderTaskStatuses applies an external task-status callback.  The
// current source of truth for task status is the per-call generation job; a
// callback that arrives while reconstruction is still pending therefore stays
// on the job and is inherited by the rows the job later creates.
func (s *Server) SetWorkOrderTaskStatuses(w http.ResponseWriter, r *http.Request) {
	var req api.SetWorkOrderTaskStatusesRequest
	if !decode(w, r, &req) {
		return
	}
	if len(req.Items) == 0 || len(req.Items) > 100 {
		writeError(w, http.StatusBadRequest, CodeValidationFailed,
			"items must contain between 1 and 100 updates", nil)
		return
	}
	updates := make([]store.WorkOrderTaskStatusUpdate, 0, len(req.Items))
	byCall := make(map[uuid.UUID]api.WorkOrderTaskStatus, len(req.Items))
	for _, item := range req.Items {
		if !workOrderTaskStatuses[item.TaskStatus] {
			writeError(w, http.StatusBadRequest, CodeValidationFailed, "unknown work order task status", nil)
			return
		}
		callID := uuid.UUID(item.CallID)
		if previous, ok := byCall[callID]; ok {
			if previous != item.TaskStatus {
				writeError(w, http.StatusBadRequest, CodeValidationFailed,
					"the same call appears with conflicting task statuses", nil)
				return
			}
			continue
		}
		byCall[callID] = item.TaskStatus
		updates = append(updates, store.WorkOrderTaskStatusUpdate{
			CallID: callID, TaskStatus: string(item.TaskStatus),
		})
	}
	updated, err := s.ledger.SetWorkOrderTaskStatuses(r.Context(), updates)
	if err != nil {
		if errors.Is(err, store.ErrWorkOrderGenerationNotFound) {
			writeError(w, http.StatusNotFound, CodeNotFound,
				"no work order generation exists for this call", nil)
			return
		}
		writeError(w, http.StatusInternalServerError, CodeStorageDown, "cannot set work order task status", nil)
		return
	}
	writeJSON(w, http.StatusOK, api.SetWorkOrderTaskStatusesResult{UpdatedWorkOrders: updated})
}
