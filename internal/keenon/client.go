// SPDX-License-Identifier: Apache-2.0

package keenon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const BaseURL = "https://console.peanut.keenonrobot.com"

const (
	tokenPath = "/api/open/oauth/token"
	orderPath = "/api/open/custom/order/create"
)

var ErrRejected = errors.New("Keenon rejected the request")

type Credentials struct {
	ClientID     string
	ClientSecret string
}

type Client struct {
	base   string
	http   *http.Client
	mu     sync.Mutex
	tokens map[string]token
	log    *slog.Logger
}

type token struct {
	access      string
	expires     time.Time
	credentials Credentials
}

func New(log *slog.Logger) *Client {
	return &Client{
		base: BaseURL,
		http: &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		tokens: make(map[string]token),
		log:    log,
	}
}

func (c *Client) access(ctx context.Context, cred Credentials) (_ string, err error) {
	c.mu.Lock()
	cached := c.tokens[cred.ClientID]
	c.mu.Unlock()
	if cached.credentials == cred && time.Now().Before(cached.expires) {
		return cached.access, nil
	}
	log := c.apiLogger(ctx, http.MethodPost, tokenPath)
	log.InfoContext(ctx, LogPrefix+"requesting Keenon token",
		"grantType", "client_credentials", "hasClientId", cred.ClientID != "", "hasClientSecret", cred.ClientSecret != "")
	started := time.Now()
	var httpStatus, expiresInSec int
	defer func() {
		args := []any{"httpStatus", httpStatus, "expiresInSec", expiresInSec, "durationMs", time.Since(started).Milliseconds()}
		if err != nil {
			log.WarnContext(ctx, LogPrefix+"Keenon token request failed", append(args, ErrorAttrs(err))...)
			return
		}
		log.InfoContext(ctx, LogPrefix+"Keenon token request completed", args...)
	}()
	body := url.Values{"client_id": {cred.ClientID}, "client_secret": {cred.ClientSecret}, "grant_type": {"client_credentials"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+tokenPath, strings.NewReader(body.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	httpStatus = resp.StatusCode
	var result struct {
		Access  string `json:"access_token"`
		Expires int    `json:"expires_in"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result) != nil || result.Access == "" || result.Expires <= 0 {
		return "", errors.New("Keenon token exchange failed")
	}
	expiresInSec = result.Expires
	lifetime := time.Duration(min(result.Expires, 86400)) * time.Second
	c.mu.Lock()
	c.tokens[cred.ClientID] = token{result.Access, time.Now().Add(lifetime - min(30*time.Second, lifetime/2)), cred}
	c.mu.Unlock()
	return result.Access, nil
}

// Prepare obtains a token before the durable submission decision.
func (c *Client) Prepare(ctx context.Context, cred Credentials) (string, error) {
	return c.access(ctx, cred)
}

func (c *Client) request(ctx context.Context, access, path string, query url.Values, payload *Order) (code int, data json.RawMessage, err error) {
	method := http.MethodGet
	var body io.Reader
	if payload != nil {
		method = http.MethodPost
	}
	log := c.apiLogger(ctx, method, path)
	if payload != nil {
		log.InfoContext(ctx, LogPrefix+"sending Keenon request",
			"storeId", payload.StoreID, "startPoint", payload.StartPoint, "endPoint", payload.EndPoint,
			"endPointName", payload.EndPointName, "remarkBytes", len(payload.Remark))
	} else {
		log.InfoContext(ctx, LogPrefix+"sending Keenon request", "storeId", query.Get("storeId"),
			"sceneCode", query.Get("sceneCode"), "caseType", query.Get("caseType"))
	}
	started := time.Now()
	var httpStatus int
	var vendorStatus *bool
	defer func() {
		args := []any{"httpStatus", httpStatus, "vendorCode", code, "durationMs", time.Since(started).Milliseconds()}
		if vendorStatus != nil {
			args = append(args, "vendorStatus", *vendorStatus)
		}
		switch {
		case err != nil:
			log.WarnContext(ctx, LogPrefix+"Keenon request failed", append(args, ErrorAttrs(err))...)
		case code != 610000:
			log.WarnContext(ctx, LogPrefix+"Keenon returned a non-success code", args...)
		default:
			log.InfoContext(ctx, LogPrefix+"Keenon response received", args...)
		}
	}()
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(data)
	}
	if len(query) != 0 {
		path += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return 0, nil, err
	}
	req.GetBody = nil
	req.Header.Set("Authorization", "Bearer "+access)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	httpStatus = resp.StatusCode
	if resp.StatusCode != http.StatusOK {
		return 0, nil, fmt.Errorf("Keenon HTTP %d", resp.StatusCode)
	}
	var result struct {
		Code   int             `json:"code"`
		Status *bool           `json:"status"`
		Data   json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&result); err != nil {
		return 0, nil, errors.New("invalid Keenon response")
	}
	vendorStatus = result.Status
	if result.Code == 610000 && result.Status != nil && !*result.Status {
		return result.Code, nil, errors.New("inconsistent Keenon response")
	}
	return result.Code, result.Data, nil
}

func list[T any](ctx context.Context, c *Client, cred Credentials, path string, query url.Values) ([]T, error) {
	for attempt := 0; attempt < 2; attempt++ {
		access, err := c.access(ctx, cred)
		if err != nil {
			return nil, err
		}
		code, data, err := c.request(ctx, access, path, query, nil)
		if err != nil {
			return nil, err
		}
		if code == 610401 && attempt == 0 {
			c.mu.Lock()
			if c.tokens[cred.ClientID].access == access {
				delete(c.tokens, cred.ClientID)
			}
			c.mu.Unlock()
			c.apiLogger(ctx, http.MethodGet, path).InfoContext(ctx, LogPrefix+"refreshing token before retrying Keenon lookup", "vendorCode", code)
			continue
		}
		if code != 610000 {
			return nil, fmt.Errorf("Keenon lookup returned code %d", code)
		}
		rows, err := decodeList[T](data)
		log := c.apiLogger(ctx, http.MethodGet, path)
		if err != nil {
			log.WarnContext(ctx, LogPrefix+"could not decode Keenon list", ErrorAttrs(err))
		} else {
			log.InfoContext(ctx, LogPrefix+"Keenon list decoded", "itemCount", len(rows))
		}
		return rows, err
	}
	return nil, errors.New("Keenon token was rejected")
}

func decodeList[T any](data json.RawMessage) ([]T, error) {
	rows := make([]T, 0)
	if len(data) > 0 && data[0] == '[' {
		err := json.Unmarshal(data, &rows)
		return rows, err
	}
	var wrapped struct {
		List []T `json:"list"`
	}
	if err := json.Unmarshal(data, &wrapped); err != nil {
		return nil, err
	}
	return append(rows, wrapped.List...), nil
}

type Store struct {
	StoreID   string `json:"storeId"`
	StoreName string `json:"storeName"`
}

type Scene struct {
	SceneCode string `json:"sceneCode"`
	SceneName string `json:"sceneName"`
}

type CaseType struct {
	CaseType string `json:"caseType"`
	CaseDesc string `json:"caseDesc"`
}

type Point struct {
	PointID   string `json:"pointId"`
	PointName string `json:"pointName"`
	Area      string `json:"area"`
	UUID      string `json:"uuid"`
	CaseType  string `json:"caseType"`
}

func (c *Client) Stores(ctx context.Context, cred Credentials) ([]Store, error) {
	return list[Store](ctx, c, cred, "/api/open/data/v1/store/list", nil)
}

func (c *Client) Scenes(ctx context.Context, cred Credentials, storeID string) ([]Scene, error) {
	return list[Scene](ctx, c, cred, "/api/open/scene/v1/info/list", url.Values{"storeId": {storeID}})
}

func (c *Client) CaseTypes(ctx context.Context, cred Credentials, sceneCode string) ([]CaseType, error) {
	return list[CaseType](ctx, c, cred, "/api/open/scene/v1/business/type/list", url.Values{"sceneCode": {sceneCode}})
}

func (c *Client) Points(ctx context.Context, cred Credentials, sceneCode, caseType string) ([]Point, error) {
	query := url.Values{"sceneCode": {sceneCode}}
	if caseType != "" {
		query.Set("caseType", caseType)
	}
	return list[Point](ctx, c, cred, "/api/open/scene/v1/target/list", query)
}

type Order struct {
	StoreID      string `json:"storeId"`
	StartPoint   string `json:"startPoint"`
	EndPoint     string `json:"endPoint"`
	EndPointName string `json:"endPointName"`
	Remark       string `json:"remark"`
}

func (c *Client) CreateOrder(ctx context.Context, access string, order Order) (string, error) {
	code, data, err := c.request(ctx, access, orderPath, nil, &order)
	if err != nil {
		return "", err
	}
	switch code {
	case 610001, 610401, 610403, 610601, 610609, 614920, 617000:
		return "", fmt.Errorf("%w (%d)", ErrRejected, code)
	case 610000:
		var result struct {
			OrderID     string          `json:"orderId"`
			OrderStatus json.RawMessage `json:"orderStatus"`
			OrderQueue  json.RawMessage `json:"orderQueue"`
		}
		if json.Unmarshal(data, &result) == nil && strings.TrimSpace(result.OrderID) != "" && len(result.OrderID) <= 128 {
			// Optional receipt metadata must never affect order acceptance.
			var status any
			var queue []json.RawMessage
			if err := json.Unmarshal(result.OrderStatus, &status); err != nil {
				status = nil
			}
			switch status.(type) {
			case string, float64:
			default:
				status = nil
			}
			_ = json.Unmarshal(result.OrderQueue, &queue)
			c.apiLogger(ctx, http.MethodPost, orderPath).InfoContext(ctx, LogPrefix+"Keenon order receipt",
				"vendorOrderId", result.OrderID, "vendorOrderStatus", status, "queueCount", len(queue))
			return result.OrderID, nil
		}
	}
	c.apiLogger(ctx, http.MethodPost, orderPath).WarnContext(ctx, LogPrefix+"Keenon order response has no confirmed order ID", "vendorCode", code)
	return "", errors.New("Keenon did not confirm an order ID")
}
