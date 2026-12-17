// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/keenon"
	"github.com/rasonyang/ai-native-callcenter/internal/store/queries"
)

var errKeenonSelection = errors.New("the selected Keenon resource is unavailable")

func (s *Server) hotelQueries(w http.ResponseWriter) *queries.Queries {
	if s.hotelDelivery == nil {
		writeHotelStorageError(w)
		return nil
	}
	return s.hotelDelivery.Queries()
}

func writeHotelStorageError(w http.ResponseWriter) {
	writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "hotel delivery storage is unavailable", nil)
}

func writeKeenonLookupError(w http.ResponseWriter, err error) {
	if errors.Is(err, errKeenonSelection) {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, err.Error(), nil)
		return
	}
	writeError(w, http.StatusBadGateway, CodeInternal, "could not load the selected Keenon resources", nil)
}

func (s *Server) findHotel(w http.ResponseWriter, r *http.Request, id uuid.UUID) (queries.Hotel, bool) {
	q := s.hotelQueries(w)
	if q == nil {
		return queries.Hotel{}, false
	}
	hotel, err := q.GetHotel(r.Context(), id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		writeError(w, http.StatusNotFound, CodeNotFound, "no such hotel", nil)
	case err != nil:
		writeHotelStorageError(w)
	default:
		return hotel, true
	}
	return queries.Hotel{}, false
}

func hotelView(h queries.Hotel) api.Hotel {
	return api.Hotel{HotelID: h.ID, Name: h.Name, PlatformID: h.PlatformID, ClientID: h.ClientID,
		HasClientSecret: h.ClientSecret != "", IsDeliveryEnabled: h.IsDeliveryEnabled,
		StoreID: h.StoreID, SceneCode: h.SceneCode, CaseType: h.CaseType, StartPointID: h.StartPointID,
		StartPointName: h.StartPointName, UpdatedAt: h.UpdatedAt.Time}
}

func (s *Server) ListHotels(w http.ResponseWriter, r *http.Request) {
	q := s.hotelQueries(w)
	if q == nil {
		return
	}
	rows, err := q.ListHotels(r.Context())
	if err != nil {
		writeHotelStorageError(w)
		return
	}
	items := make([]api.Hotel, 0, len(rows))
	for _, hotel := range rows {
		items = append(items, hotelView(hotel))
	}
	writeJSON(w, http.StatusOK, api.HotelList{Items: items})
}

func (s *Server) GetHotelForEdit(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	h, ok := s.findHotel(w, r, id)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, api.HotelEdit{HotelID: h.ID, Name: h.Name, PlatformID: h.PlatformID,
		ClientID: h.ClientID, ClientSecret: h.ClientSecret, HasClientSecret: h.ClientSecret != "",
		StoreID: h.StoreID, SceneCode: h.SceneCode, CaseType: h.CaseType, StartPointID: h.StartPointID,
		StartPointName: h.StartPointName, IsDeliveryEnabled: h.IsDeliveryEnabled, UpdatedAt: h.UpdatedAt.Time,
		WebhookPath: "/api/v1/webhooks/keenon/hotels/" + h.ID.String()})
}

func hotelBody(w http.ResponseWriter, r *http.Request, out any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(out) != nil || dec.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, CodeValidationFailed, "invalid hotel request", nil)
		return false
	}
	return true
}

func hotelField(w http.ResponseWriter, name, value string, maximum int, required bool) bool {
	if (!required || strings.TrimSpace(value) != "") && utf8.RuneCountInString(value) <= maximum && !strings.ContainsRune(value, 0) {
		return true
	}
	writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "invalid hotel configuration field", map[string]any{"field": name})
	return false
}

func writeHotelSaveError(w http.ResponseWriter, err error) {
	var pgErr *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &pgErr) && pgErr.Code == "23505") {
		writeError(w, http.StatusConflict, CodeConflict, "hotel configuration changed or platform ID or client ID is already in use", nil)
		return
	}
	writeHotelStorageError(w)
}

func (s *Server) CreateHotel(w http.ResponseWriter, r *http.Request) {
	q := s.hotelQueries(w)
	if q == nil {
		return
	}
	var in api.HotelCreate
	if !hotelBody(w, r, &in) {
		return
	}
	in.PlatformID, in.Name, in.ClientID = strings.TrimSpace(in.PlatformID), strings.TrimSpace(in.Name), strings.TrimSpace(in.ClientID)
	if !hotelField(w, "platformId", in.PlatformID, 128, true) || !hotelField(w, "name", in.Name, 120, true) ||
		!hotelField(w, "clientId", in.ClientID, 256, true) || !hotelField(w, "clientSecret", in.ClientSecret, 512, true) {
		return
	}
	row, err := q.CreateHotel(r.Context(), queries.CreateHotelParams{ID: uuid.New(), PlatformID: in.PlatformID,
		Name: in.Name, ClientID: in.ClientID, ClientSecret: in.ClientSecret})
	if err != nil {
		writeHotelSaveError(w, err)
		slog.WarnContext(r.Context(), keenon.LogPrefix+"could not create hotel configuration",
			"platformId", in.PlatformID, keenon.ErrorAttrs(err))
		return
	}
	slog.InfoContext(r.Context(), keenon.LogPrefix+"hotel configuration created",
		"hotelId", row.ID, "platformId", row.PlatformID, "isDeliveryEnabled", row.IsDeliveryEnabled, "httpStatus", 201)
	writeJSON(w, http.StatusCreated, hotelView(row))
}

func (s *Server) UpdateHotel(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	h, ok := s.findHotel(w, r, id)
	if !ok {
		return
	}
	var in api.HotelUpdate
	if !hotelBody(w, r, &in) {
		return
	}
	in.Name, in.ClientID = strings.TrimSpace(in.Name), strings.TrimSpace(in.ClientID)
	secret := h.ClientSecret
	if in.ClientSecret != nil {
		secret = *in.ClientSecret
	}
	if !hotelField(w, "name", in.Name, 120, true) || !hotelField(w, "clientId", in.ClientID, 256, true) ||
		!hotelField(w, "clientSecret", secret, 512, true) ||
		!hotelField(w, "storeId", in.StoreID, 128, in.IsDeliveryEnabled || in.SceneCode != "") ||
		!hotelField(w, "sceneCode", in.SceneCode, 128, in.IsDeliveryEnabled || in.StartPointID != "" || in.CaseType != "") ||
		!hotelField(w, "caseType", in.CaseType, 128, false) || !hotelField(w, "startPointId", in.StartPointID, 128, in.IsDeliveryEnabled) {
		return
	}
	pointName := h.StartPointName
	changed := in.StoreID != h.StoreID || in.SceneCode != h.SceneCode || in.CaseType != h.CaseType ||
		in.StartPointID != h.StartPointID || in.ClientID != h.ClientID || secret != h.ClientSecret
	if in.StoreID != "" && (changed || (in.IsDeliveryEnabled && !h.IsDeliveryEnabled)) {
		ctx, cancel := context.WithTimeout(keenon.WithLogContext(r.Context(), id, uuid.Nil), 35*time.Second)
		defer cancel()
		cred := keenon.Credentials{ClientID: in.ClientID, ClientSecret: secret}
		var err error
		pointName, err = s.validateKeenonSelection(ctx, cred, in)
		if err != nil {
			slog.WarnContext(ctx, keenon.LogPrefix+"hotel configuration validation failed",
				"hotelId", id, "storeId", in.StoreID, "sceneCode", in.SceneCode, "caseType", in.CaseType,
				"startPointId", in.StartPointID, "isDeliveryEnabled", in.IsDeliveryEnabled, keenon.ErrorAttrs(err))
			writeKeenonLookupError(w, err)
			return
		}
	}
	if in.StartPointID == "" {
		pointName = ""
	}
	row, err := s.hotelDelivery.Queries().UpdateHotel(r.Context(), queries.UpdateHotelParams{ID: id, Name: in.Name,
		ClientID: in.ClientID, ClientSecret: secret, StoreID: in.StoreID, SceneCode: in.SceneCode, CaseType: in.CaseType,
		StartPointID: in.StartPointID, StartPointName: pointName, IsDeliveryEnabled: in.IsDeliveryEnabled, UpdatedAt: h.UpdatedAt})
	if err != nil {
		slog.WarnContext(r.Context(), keenon.LogPrefix+"could not save hotel configuration",
			"hotelId", id, keenon.ErrorAttrs(err))
		writeHotelSaveError(w, err)
		return
	}
	slog.InfoContext(r.Context(), keenon.LogPrefix+"hotel configuration saved", "hotelId", id,
		"storeId", row.StoreID, "sceneCode", row.SceneCode, "caseType", row.CaseType, "startPointId", row.StartPointID,
		"wasDeliveryEnabled", h.IsDeliveryEnabled, "isDeliveryEnabled", row.IsDeliveryEnabled, "httpStatus", 200)
	writeJSON(w, http.StatusOK, hotelView(row))
}

func (s *Server) validateKeenonSelection(ctx context.Context, cred keenon.Credentials, in api.HotelUpdate) (string, error) {
	client := s.hotelDelivery.Client()
	stores, err := client.Stores(ctx, cred)
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(stores, func(store keenon.Store) bool { return store.StoreID == in.StoreID }) {
		return "", errKeenonSelection
	}
	if in.SceneCode == "" {
		return "", nil
	}
	if err := s.authorizedKeenonScene(ctx, cred, in.StoreID, in.SceneCode); err != nil {
		return "", err
	}
	if in.CaseType != "" {
		items, err := client.CaseTypes(ctx, cred, in.SceneCode)
		if err != nil {
			return "", err
		}
		if !slices.ContainsFunc(items, func(item keenon.CaseType) bool { return item.CaseType == in.CaseType }) {
			return "", errKeenonSelection
		}
	}
	if in.StartPointID == "" {
		return "", nil
	}
	points, err := client.Points(ctx, cred, in.SceneCode, in.CaseType)
	if err != nil {
		return "", err
	}
	var matches int
	var name string
	for _, point := range points {
		if point.PointID == in.StartPointID {
			matches++
			name = point.PointName
		}
	}
	if matches != 1 {
		return "", errKeenonSelection
	}
	return name, nil
}

func (s *Server) ListHotelKeenonStores(w http.ResponseWriter, r *http.Request, hotelID uuid.UUID) {
	h, ok := s.findHotel(w, r, hotelID)
	if !ok {
		return
	}
	ctx := keenon.WithLogContext(r.Context(), hotelID, uuid.Nil)
	rows, err := s.hotelDelivery.Client().Stores(ctx, keenon.CredentialsFor(h))
	if err != nil {
		writeKeenonLookupError(w, err)
		return
	}
	items := make([]api.KeenonStore, 0, len(rows))
	for _, v := range rows {
		items = append(items, api.KeenonStore{StoreID: v.StoreID, StoreName: v.StoreName})
	}
	writeJSON(w, http.StatusOK, api.KeenonStoreList{Items: items})
}

func (s *Server) ListHotelKeenonScenes(w http.ResponseWriter, r *http.Request, hotelID uuid.UUID, params api.ListHotelKeenonScenesParams) {
	h, ok := s.findHotel(w, r, hotelID)
	if !ok || !hotelField(w, "storeId", params.StoreID, 128, true) {
		return
	}
	ctx := keenon.WithLogContext(r.Context(), hotelID, uuid.Nil)
	rows, err := s.hotelDelivery.Client().Scenes(ctx, keenon.CredentialsFor(h), params.StoreID)
	if err != nil {
		writeKeenonLookupError(w, err)
		return
	}
	items := make([]api.KeenonScene, 0, len(rows))
	for _, v := range rows {
		items = append(items, api.KeenonScene{SceneCode: v.SceneCode, SceneName: v.SceneName})
	}
	writeJSON(w, http.StatusOK, api.KeenonSceneList{Items: items})
}

func (s *Server) authorizedKeenonScene(ctx context.Context, cred keenon.Credentials, storeID, sceneCode string) error {
	scenes, err := s.hotelDelivery.Client().Scenes(ctx, cred, storeID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(scenes, func(scene keenon.Scene) bool { return scene.SceneCode == sceneCode }) {
		return errKeenonSelection
	}
	return nil
}

func (s *Server) ListHotelKeenonCaseTypes(w http.ResponseWriter, r *http.Request, hotelID uuid.UUID, params api.ListHotelKeenonCaseTypesParams) {
	h, ok := s.findHotel(w, r, hotelID)
	if !ok || !hotelField(w, "storeId", params.StoreID, 128, true) || !hotelField(w, "sceneCode", params.SceneCode, 128, true) {
		return
	}
	cred := keenon.CredentialsFor(h)
	ctx := keenon.WithLogContext(r.Context(), hotelID, uuid.Nil)
	if err := s.authorizedKeenonScene(ctx, cred, params.StoreID, params.SceneCode); err != nil {
		writeKeenonLookupError(w, err)
		return
	}
	rows, err := s.hotelDelivery.Client().CaseTypes(ctx, cred, params.SceneCode)
	if err != nil {
		writeKeenonLookupError(w, err)
		return
	}
	items := make([]api.KeenonCaseType, 0, len(rows))
	for _, v := range rows {
		items = append(items, api.KeenonCaseType{CaseType: v.CaseType, CaseDesc: v.CaseDesc})
	}
	writeJSON(w, http.StatusOK, api.KeenonCaseTypeList{Items: items})
}

func (s *Server) ListHotelKeenonPoints(w http.ResponseWriter, r *http.Request, hotelID uuid.UUID, params api.ListHotelKeenonPointsParams) {
	h, ok := s.findHotel(w, r, hotelID)
	var caseType string
	if params.CaseType != nil {
		caseType = *params.CaseType
	}
	if !ok || !hotelField(w, "storeId", params.StoreID, 128, true) || !hotelField(w, "sceneCode", params.SceneCode, 128, true) ||
		!hotelField(w, "caseType", caseType, 128, false) {
		return
	}
	cred := keenon.CredentialsFor(h)
	ctx := keenon.WithLogContext(r.Context(), hotelID, uuid.Nil)
	if err := s.authorizedKeenonScene(ctx, cred, params.StoreID, params.SceneCode); err != nil {
		writeKeenonLookupError(w, err)
		return
	}
	rows, err := s.hotelDelivery.Client().Points(ctx, cred, params.SceneCode, caseType)
	if err != nil {
		writeKeenonLookupError(w, err)
		return
	}
	items := make([]api.KeenonPoint, 0, len(rows))
	for _, v := range rows {
		items = append(items, api.KeenonPoint{PointID: v.PointID, PointName: v.PointName, Area: v.Area, UUID: v.UUID, CaseType: v.CaseType})
	}
	writeJSON(w, http.StatusOK, api.KeenonPointList{Items: items})
}

func (s *Server) ListHotelDeliveryOrders(w http.ResponseWriter, r *http.Request, params api.ListHotelDeliveryOrdersParams) {
	q := s.hotelQueries(w)
	if q == nil {
		return
	}
	limit, offset := 50, 0
	if params.Limit != nil {
		limit = *params.Limit
	}
	if params.Offset != nil {
		offset = *params.Offset
	}
	if limit < 1 || limit > 200 || offset < 0 || offset > 1<<31-1 ||
		(params.Status != nil && !params.Status.Valid()) ||
		(params.From != nil && params.To != nil && !params.From.Before(*params.To)) {
		writeError(w, http.StatusBadRequest, CodeValidationFailed, "invalid delivery status, pagination or creation time window", nil)
		return
	}
	filter := queries.ListHotelDeliveriesParams{HotelID: params.HotelID, PageLimit: int32(limit), PageOffset: int32(offset)}
	if params.Status != nil {
		filter.Status = string(*params.Status)
	}
	if params.From != nil {
		filter.FromAt = pgtype.Timestamptz{Time: *params.From, Valid: true}
	}
	if params.To != nil {
		filter.ToAt = pgtype.Timestamptz{Time: *params.To, Valid: true}
	}
	rows, err := q.ListHotelDeliveries(r.Context(), filter)
	if err != nil {
		writeHotelStorageError(w)
		return
	}
	total, err := q.CountHotelDeliveries(r.Context(), queries.CountHotelDeliveriesParams{
		HotelID: filter.HotelID, Status: filter.Status, FromAt: filter.FromAt, ToAt: filter.ToAt})
	if err != nil {
		writeHotelStorageError(w)
		return
	}
	items := make([]api.HotelDeliveryOrder, 0, len(rows))
	for _, row := range rows {
		items = append(items, deliveryView(queries.GetHotelDeliveryRow(row)))
	}
	writeJSON(w, http.StatusOK, api.HotelDeliveryOrderList{Items: items, Total: int(total)})
}

func (s *Server) GetHotelDeliveryOrder(w http.ResponseWriter, r *http.Request, callID uuid.UUID) {
	q := s.hotelQueries(w)
	if q == nil {
		return
	}
	row, err := q.GetHotelDelivery(r.Context(), callID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		writeError(w, http.StatusNotFound, CodeNotFound, "no such hotel delivery order", nil)
	case err != nil:
		writeHotelStorageError(w)
	default:
		writeJSON(w, http.StatusOK, deliveryView(row))
	}
}

func deliveryView(row queries.GetHotelDeliveryRow) api.HotelDeliveryOrder {
	out := api.HotelDeliveryOrder{CallID: row.CallID, HotelID: row.HotelID, HotelName: row.HotelName,
		RoomNumber: row.RoomNumber, Remark: row.Remark, StartPointID: row.StartPointID, StartPointName: row.StartPointName,
		EndPointID: row.EndPointID, Status: api.HotelDeliveryStatus(row.Status), Reason: row.Reason,
		CreatedAt: row.CreatedAt.Time, UpdatedAt: row.UpdatedAt.Time}
	if row.VendorOrderID != nil {
		out.VendorOrderID = *row.VendorOrderID
	}
	if row.VendorOrderStatus != nil {
		code := int(*row.VendorOrderStatus)
		out.VendorOrderStatus = &code
	}
	return out
}

func (s *Server) ReceiveKeenonOrderStatus(w http.ResponseWriter, r *http.Request, hotelID uuid.UUID, params api.ReceiveKeenonOrderStatusParams) {
	log := slog.Default().With("hotelId", hotelID)
	q := s.hotelQueries(w)
	if q == nil {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err != nil {
		log.WarnContext(r.Context(), keenon.LogPrefix+"could not read callback body", "httpStatus", 400, keenon.ErrorAttrs(err))
		writeError(w, http.StatusBadRequest, CodeValidationFailed, "invalid callback body", nil)
		return
	}
	h, err := q.GetHotel(r.Context(), hotelID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		log.ErrorContext(r.Context(), keenon.LogPrefix+"could not load callback hotel", "httpStatus", 503, keenon.ErrorAttrs(err))
		writeHotelStorageError(w)
		return
	}
	if err != nil || !keenon.IsValidSignature(time.Now(), h.ClientSecret, params.XTimestamp, params.XNonce, params.XSignature, body) {
		log.WarnContext(r.Context(), keenon.LogPrefix+"callback signature rejected", "httpStatus", 401,
			"reason", "INVALID_SIGNATURE_OR_HOTEL")
		writeError(w, http.StatusUnauthorized, CodeInvalidCredentials, "invalid Keenon callback signature", nil)
		return
	}
	var update api.KeenonOrderStatus
	if json.Unmarshal(body, &update) != nil || strings.TrimSpace(update.OrderNo) != update.OrderNo ||
		update.OrderNo == "" || len(update.OrderNo) > 128 || strings.ContainsRune(update.OrderNo, 0) ||
		update.OrderStatus < 1 || update.OrderStatus > 1<<31-1 {
		log.WarnContext(r.Context(), keenon.LogPrefix+"callback payload rejected", "httpStatus", 400, "bodyBytes", len(body))
		writeError(w, http.StatusBadRequest, CodeValidationFailed, "invalid Keenon order status", nil)
		return
	}
	var atPickup bool
	if update.LogisticsList != nil {
		atPickup = slices.ContainsFunc(*update.LogisticsList, func(item api.KeenonLogistics) bool { return item.LogisticsStatus == 505 })
	}
	if err := s.hotelDelivery.RecordUpdate(r.Context(), hotelID, params.XNonce, update.OrderNo, int32(update.OrderStatus), atPickup); err != nil {
		writeHotelStorageError(w)
		return
	}
	w.WriteHeader(http.StatusOK)
}
