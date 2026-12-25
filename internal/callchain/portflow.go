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

// PortRow is one row of the link-port table. Source and destination are the
// flow's two endpoints as first observed; Direction says which way this row
// travelled between them. RTP starts with the local FreeSWITCH endpoint.
type PortRow struct {
	OccurredAt         time.Time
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
	Events      []capturedEvent `json:"events"`
	FSLogs      []capturedFSLog `json:"fsLogs"`
	Warnings    []string        `json:"warnings"`
	IsTruncated bool            `json:"isTruncated"`
}

type capturedEvent struct {
	Event              string `json:"event"`
	Time               string `json:"time"`
	SourceAddress      string `json:"sourceAddress"`
	DestinationAddress string `json:"destinationAddress"`
	Record             struct {
		Time        string         `json:"time"`
		Source      string         `json:"source"`
		Destination string         `json:"destination"`
		StartLine   string         `json:"startLine"`
		Headers     map[string]any `json:"headers"`
	} `json:"record"`
}

type capturedFSLog struct {
	Time    string `json:"time"`
	Message string `json:"message"`
}

func buildPortFlow(payload capturedTrace) PortFlow {
	flow := PortFlow{
		Rows:     append(sipPortRows(payload.Events), rtpPortRows(payload.FSLogs)...),
		Warnings: append([]string(nil), payload.Warnings...),
	}
	sort.SliceStable(flow.Rows, func(i, j int) bool {
		return flow.Rows[i].OccurredAt.Before(flow.Rows[j].OccurredAt)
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

func sipPortRows(events []capturedEvent) []PortRow {
	flows := map[string]traceFlow{}
	rows := make([]PortRow, 0, len(events))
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
		key := tracePairKey(src.addr, dst.addr)
		pair, ok := flows[key]
		if !ok {
			pair = traceFlow{left: src, right: dst}
			flows[key] = pair
		}
		direction := PortDirectionIn
		if src.addr == pair.left.addr && dst.addr == pair.right.addr {
			direction = PortDirectionOut
		}
		at := parseTraceTime(event.Record.Time)
		if at.IsZero() {
			at = parseTraceTime(event.Time)
		}
		content, note := sipRowText(startLine, event.Record.Headers)
		rows = append(rows, PortRow{
			OccurredAt:         at,
			SourceAddress:      pair.left.addr,
			SourcePort:         pair.left.port,
			Direction:          direction,
			DestinationAddress: pair.right.addr,
			DestinationPort:    pair.right.port,
			Content:            content,
			Note:               note,
		})
	}
	return rows
}

func rtpPortRows(logs []capturedFSLog) []PortRow {
	rows := make([]PortRow, 0)
	seen := map[string]bool{}
	for _, entry := range logs {
		match := audioRTPLine.FindStringSubmatch(entry.Message)
		if len(match) == 0 {
			continue
		}
		local, localPort, remote, remotePort := match[1], atoiPort(match[2]), match[3], atoiPort(match[4])
		codec, _ := strconv.Atoi(match[5])
		ptime, _ := strconv.Atoi(match[6])
		if localPort == 0 || remotePort == 0 {
			continue
		}
		key := local + ":" + match[2] + "|" + remote + ":" + match[4] + "|" + match[5]
		if seen[key] {
			continue
		}
		seen[key] = true
		at := parseTraceTime(entry.Time)
		content := fmt.Sprintf("RTP (%s, %dms)", rtpCodec(codec), ptime)
		note := "FreeSWITCH RTP 端点 " + local + ":" + match[2] + " ↔ " + remote + ":" + match[4]
		localAddr := net.JoinHostPort(strings.Trim(local, "[]"), match[2])
		remoteAddr := net.JoinHostPort(strings.Trim(remote, "[]"), match[4])
		rows = append(rows,
			PortRow{
				OccurredAt: at, SourceAddress: localAddr, SourcePort: localPort,
				Direction: PortDirectionOut, DestinationAddress: remoteAddr,
				DestinationPort: remotePort, Content: content, Note: note,
			},
			PortRow{
				OccurredAt: at, SourceAddress: localAddr, SourcePort: localPort,
				Direction: PortDirectionIn, DestinationAddress: remoteAddr,
				DestinationPort: remotePort, Content: content, Note: note,
			},
		)
	}
	return rows
}

var audioRTPLine = regexp.MustCompile(
	`AUDIO RTP \[[^\]]+\] (\S+) port (\d+) -> (\S+) port (\d+) codec: (\d+) ms: (\d+)`,
)

func parseTraceEndpoint(value string) (traceEndpoint, bool) {
	_, portText, err := net.SplitHostPort(value)
	if err != nil {
		return traceEndpoint{}, false
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port <= 0 || port > 65535 {
		return traceEndpoint{}, false
	}
	return traceEndpoint{addr: value, port: port}, true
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
