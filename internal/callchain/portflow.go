// SPDX-License-Identifier: Apache-2.0

package callchain

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	PortDirectionOut = "OUT"
	PortDirectionIn  = "IN"

	PortProtocolSIP = "SIP"
	PortProtocolRTP = "RTP"

	PortLegCaller = "CALLER"
	PortLegAI     = "AI"
	PortLegOther  = "OTHER"

	maxPortFlowRows = 2000
)

// PortFlow is the ordered network view for one call: the SIP messages the
// capture saw, with the RTP endpoints FreeSWITCH established for every leg.
// It is fetched from the independent call-trace viewer when one is configured;
// the call-chain importer does not ingest raw packet data.
type PortFlow struct {
	Rows     []PortRow
	Warnings []string
}

// PortRow is one row of the link-port table. Leg names which call leg the row
// belongs to (caller, AI bot or another leg such as an agent, queue or
// outbound leg) and Protocol is SIP or RTP. Source and destination are the
// actual sender and receiver of this message or RTP direction; Direction is
// relative to FreeSWITCH (IN toward it, OUT from it).
type PortRow struct {
	OccurredAt         time.Time
	Leg                string
	Protocol           string
	SourceAddress      string
	SourcePort         int
	Direction          string
	DestinationAddress string
	DestinationPort    int
	Content            string
	Note               string
}

type PortTrace struct {
	baseURL string
	client  *http.Client
}

func NewPortTrace(baseURL string) *PortTrace {
	return &PortTrace{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		client:  &http.Client{Timeout: 5 * time.Second},
	}
}

// Load reads one call's capture rows from the configured call-trace viewer.
// A missing configuration is an empty answer with a warning, not an error,
// so the rest of the call-chain detail stays available.
func (p *PortTrace) Load(ctx context.Context, callID uuid.UUID) (PortFlow, error) {
	if p == nil || p.baseURL == "" {
		return PortFlow{Warnings: []string{"未配置 SIP/RTP 链路端口数据源。"}}, nil
	}
	endpoint := p.baseURL + "/call-trace?callId=" + url.QueryEscape(callID.String())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return PortFlow{}, fmt.Errorf("build call-trace request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return PortFlow{}, fmt.Errorf("read call-trace viewer: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return PortFlow{}, fmt.Errorf("call-trace viewer returned %s", resp.Status)
	}
	var payload capturedTrace
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&payload); err != nil {
		return PortFlow{}, fmt.Errorf("decode call-trace payload: %w", err)
	}
	return buildPortFlow(payload), nil
}

type capturedTrace struct {
	Events      []capturedEvent   `json:"events"`
	FSLogs      []capturedFSLog   `json:"fsLogs"`
	ChannelLegs map[string]string `json:"channelLegs"`
	Warnings    []string          `json:"warnings"`
	IsTruncated bool              `json:"isTruncated"`
}

type capturedEvent struct {
	Event              string `json:"event"`
	Time               string `json:"time"`
	Leg                string `json:"leg"`
	Direction          string `json:"direction"`
	SourceAddress      string `json:"sourceAddress"`
	DestinationAddress string `json:"destinationAddress"`
	Background         bool   `json:"background"`
	BackgroundNote     string `json:"backgroundNote"`
	Record             struct {
		Time        string         `json:"time"`
		Source      string         `json:"source"`
		Destination string         `json:"destination"`
		StartLine   string         `json:"startLine"`
		Headers     map[string]any `json:"headers"`
	} `json:"record"`
}

type capturedFSLog struct {
	Time      string `json:"time"`
	ChannelID string `json:"channelId"`
	Message   string `json:"message"`
}

func buildPortFlow(payload capturedTrace) PortFlow {
	sipRows, anchors := sipPortRows(payload.Events)
	rtpRows := rtpPortRows(payload.FSLogs, payload.ChannelLegs)
	for i := range rtpRows {
		anchor := anchors[rtpRows[i].Leg]
		if !anchor.IsZero() && !rtpRows[i].OccurredAt.IsZero() && rtpRows[i].OccurredAt.Before(anchor) {
			// The capture clock and the switch log clock differ by a few
			// milliseconds, and FreeSWITCH opens RTP while it handles the
			// INVITE. Keep each leg's SIP handshake (through ACK when it was
			// captured) before its media rows.
			rtpRows[i].OccurredAt = anchor
		}
	}
	flow := PortFlow{
		Rows:     append(sipRows, rtpRows...),
		Warnings: append([]string(nil), payload.Warnings...),
	}
	missingTime := false
	for _, row := range flow.Rows {
		if row.OccurredAt.IsZero() {
			missingTime = true
			break
		}
	}
	if missingTime {
		flow.Warnings = append(flow.Warnings, "部分链路端口记录缺少有效时间，已排在最后。")
	}
	sort.SliceStable(flow.Rows, func(i, j int) bool {
		left, right := flow.Rows[i].OccurredAt, flow.Rows[j].OccurredAt
		if left.IsZero() != right.IsZero() {
			return right.IsZero()
		}
		return left.Before(right)
	})
	if len(flow.Rows) > maxPortFlowRows {
		flow.Rows = flow.Rows[:maxPortFlowRows]
		flow.Warnings = append(flow.Warnings, "链路端口超过显示上限，已截断。")
	}
	if payload.IsTruncated {
		flow.Warnings = append(flow.Warnings, "抓包或交换机日志被截断，链路端口可能不完整。")
	}
	if len(flow.Rows) == 0 {
		flow.Warnings = append(flow.Warnings, "没有可关联的 SIP 报文或 RTP 端点。")
	}
	flow.Warnings = uniqueStrings(flow.Warnings)
	return flow
}

type traceEndpoint struct {
	addr string
	port int
}

type traceFlow struct {
	left  traceEndpoint
	right traceEndpoint
}

// sipPortRows returns the SIP rows and, per leg, the time its call was
// established: the first ACK after a 2xx answer when captured, else the first
// 2xx answer to an INVITE, else the INVITE itself.
func sipPortRows(events []capturedEvent) ([]PortRow, map[string]time.Time) {
	flows := map[string]traceFlow{}
	rows := make([]PortRow, 0, len(events))
	type legAnchor struct {
		invite   time.Time
		answered time.Time
		acked    time.Time
	}
	legs := map[string]*legAnchor{}
	for _, event := range events {
		startLine := strings.TrimSpace(event.Record.StartLine)
		if startLine == "" || event.Event != "SIP_MESSAGE" {
			continue
		}
		source := event.Record.Source
		if source == "" {
			source = event.SourceAddress
		}
		destination := event.Record.Destination
		if destination == "" {
			destination = event.DestinationAddress
		}
		src, sourceOK := parseTraceEndpoint(source)
		dst, destinationOK := parseTraceEndpoint(destination)
		if !sourceOK || !destinationOK {
			continue
		}
		leg := normalizePortLeg(event.Leg)
		direction := event.Direction
		if direction != PortDirectionIn && direction != PortDirectionOut {
			// Fall back to the first-seen orientation when the viewer did not
			// classify the direction.
			key := tracePairKey(src.addr, dst.addr)
			pair, ok := flows[key]
			if !ok {
				pair = traceFlow{left: src, right: dst}
				flows[key] = pair
			}
			direction = PortDirectionIn
			if src.addr == pair.left.addr && dst.addr == pair.right.addr {
				direction = PortDirectionOut
			}
		}
		at := parseTraceTime(event.Record.Time)
		if at.IsZero() {
			at = parseTraceTime(event.Time)
		}
		content, note := sipRowText(startLine, event.Record.Headers)
		if event.Background {
			note = event.BackgroundNote
		}
		rows = append(rows, PortRow{
			OccurredAt:         at,
			Leg:                leg,
			Protocol:           PortProtocolSIP,
			SourceAddress:      src.addr,
			SourcePort:         src.port,
			Direction:          direction,
			DestinationAddress: dst.addr,
			DestinationPort:    dst.port,
			Content:            content,
			Note:               note,
		})
		anchor := legs[leg]
		if anchor == nil {
			anchor = &legAnchor{}
			legs[leg] = anchor
		}
		if strings.HasPrefix(startLine, "INVITE ") && !at.IsZero() &&
			(anchor.invite.IsZero() || at.Before(anchor.invite)) {
			anchor.invite = at
		}
		if status, ok := sipStatus(startLine); ok && status >= 200 && status < 300 &&
			cseqMethod(event.Record.Headers) == "INVITE" && !at.IsZero() &&
			(anchor.answered.IsZero() || at.Before(anchor.answered)) {
			anchor.answered = at
		}
		if strings.HasPrefix(startLine, "ACK ") && !at.IsZero() &&
			(anchor.acked.IsZero() || at.Before(anchor.acked)) {
			anchor.acked = at
		}
	}
	anchors := make(map[string]time.Time, len(legs))
	for leg, anchor := range legs {
		if !anchor.acked.IsZero() {
			anchors[leg] = anchor.acked
		} else if !anchor.answered.IsZero() {
			anchors[leg] = anchor.answered
		} else if !anchor.invite.IsZero() {
			anchors[leg] = anchor.invite
		}
	}
	return rows, anchors
}

func rtpPortRows(logs []capturedFSLog, channelLegs map[string]string) []PortRow {
	rows := make([]PortRow, 0)
	seen := map[string]bool{}
	for _, entry := range logs {
		match := audioRTPLine.FindStringSubmatch(entry.Message)
		if len(match) == 0 {
			continue
		}
		channel, local, localPort, remote, remotePort := match[1], match[2], atoiPort(match[3]), match[4], atoiPort(match[5])
		codec, _ := strconv.Atoi(match[6])
		ptime, _ := strconv.Atoi(match[7])
		if localPort == 0 || remotePort == 0 {
			continue
		}
		key := local + ":" + match[3] + "|" + remote + ":" + match[5] + "|" + match[6]
		if seen[key] {
			continue
		}
		seen[key] = true
		at := parseTraceTime(entry.Time)
		leg := portChannelLeg(channelLegs, entry.ChannelID)
		content := fmt.Sprintf("RTP (%s, %dms)", rtpCodec(codec), ptime)
		note := "FreeSWITCH 通道 " + channel
		localAddr := strings.Trim(local, "[]")
		remoteAddr := strings.Trim(remote, "[]")
		rows = append(rows,
			PortRow{
				OccurredAt: at, Leg: leg, Protocol: PortProtocolRTP,
				SourceAddress: localAddr, SourcePort: localPort,
				Direction: PortDirectionOut, DestinationAddress: remoteAddr,
				DestinationPort: remotePort, Content: content, Note: note,
			},
			PortRow{
				OccurredAt: at, Leg: leg, Protocol: PortProtocolRTP,
				SourceAddress: remoteAddr, SourcePort: remotePort,
				Direction: PortDirectionIn, DestinationAddress: localAddr,
				DestinationPort: localPort, Content: content, Note: note,
			},
		)
	}
	return rows
}

var audioRTPLine = regexp.MustCompile(
	`AUDIO RTP \[([^\]]+)\] (\S+) port (\d+) -> (\S+) port (\d+) codec: (\d+) ms: (\d+)`,
)

func normalizePortLeg(value string) string {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case PortLegCaller:
		return PortLegCaller
	case PortLegAI:
		return PortLegAI
	default:
		return PortLegOther
	}
}

func portChannelLeg(channelLegs map[string]string, channelID string) string {
	if leg, ok := channelLegs[channelID]; ok {
		return normalizePortLeg(leg)
	}
	for key, leg := range channelLegs {
		if strings.EqualFold(key, channelID) {
			return normalizePortLeg(leg)
		}
	}
	return PortLegOther
}

func sipStatus(startLine string) (int, bool) {
	if !strings.HasPrefix(startLine, "SIP/2.0 ") {
		return 0, false
	}
	fields := strings.Fields(startLine)
	if len(fields) < 2 {
		return 0, false
	}
	status, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, false
	}
	return status, true
}

func cseqMethod(headers map[string]any) string {
	fields := strings.Fields(traceHeader(headers, "cseq"))
	if len(fields) == 0 {
		return ""
	}
	return strings.ToUpper(fields[len(fields)-1])
}

func parseTraceEndpoint(value string) (traceEndpoint, bool) {
	host, portText, err := net.SplitHostPort(value)
	if err != nil {
		return traceEndpoint{}, false
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port <= 0 || port > 65535 {
		return traceEndpoint{}, false
	}
	return traceEndpoint{addr: host, port: port}, true
}

func tracePairKey(a, b string) string {
	if a > b {
		a, b = b, a
	}
	return a + "|" + b
}

func parseTraceTime(value string) time.Time {
	at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(value))
	if err != nil {
		return time.Time{}
	}
	return at
}

func sipRowText(startLine string, headers map[string]any) (content, note string) {
	if strings.HasPrefix(startLine, "SIP/2.0 ") {
		content = strings.TrimSpace(strings.TrimPrefix(startLine, "SIP/2.0 "))
		return content, "SIP Status " + content
	}
	fields := strings.Fields(startLine)
	if len(fields) == 0 {
		return "", ""
	}
	method := fields[0]
	content = method
	if method == "INVITE" {
		note = "SIP INVITE"
		if from := traceHeader(headers, "from"); from != "" {
			note += " From: " + from
		}
		return content, truncate(note, 400)
	}
	note = "SIP Request " + method
	if cseq := traceHeader(headers, "cseq"); cseq != "" {
		note += " CSeq: " + cseq
	}
	return content, truncate(note, 400)
}

func traceHeader(headers map[string]any, name string) string {
	for key, value := range headers {
		if !strings.EqualFold(key, name) {
			continue
		}
		switch typed := value.(type) {
		case string:
			return truncate(typed, 240)
		case []any:
			if len(typed) > 0 {
				return truncate(valueString(typed[0]), 240)
			}
		}
	}
	return ""
}

func rtpCodec(payload int) string {
	switch payload {
	case 0:
		return "PCMU/G.711U"
	case 8:
		return "PCMA/G.711A"
	case 9:
		return "G.722"
	case 18:
		return "G.729"
	default:
		return "PT " + strconv.Itoa(payload)
	}
}

func atoiPort(value string) int {
	port, _ := strconv.Atoi(value)
	return port
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}
