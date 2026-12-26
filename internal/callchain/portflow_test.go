// SPDX-License-Identifier: Apache-2.0

package callchain

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const (
	portFlowCallerChannel = "01a2ab25-acda-711c-b808-8b3fb4aa9731"
	portFlowAIChannel     = "01a2ab25-acda-711c-b808-8b3fb4aa9732"
	portFlowOtherChannel  = "01a2ab25-acda-711c-b808-8b3fb4aa9733"
)

const portFlowPayload = `{
  "events": [
    {
      "event": "SIP_MESSAGE",
      "time": "2026-12-25T03:01:42.729237+00:00",
      "leg": "CALLER",
      "direction": "IN",
      "sourceAddress": "192.0.2.1:5060",
      "destinationAddress": "10.0.0.1:5080",
      "record": {
        "time": "2026-12-25T03:01:42.729237+00:00",
        "source": "192.0.2.1:5060",
        "destination": "10.0.0.1:5080",
        "startLine": "INVITE sip:8003@10.0.0.1:5080 SIP/2.0",
        "headers": {
          "from": ["<sip:2123@192.0.2.1:5060>"],
          "cseq": ["100660 INVITE"]
        }
      }
    },
    {
      "event": "SIP_MESSAGE",
      "time": "2026-12-25T03:01:42.730378+00:00",
      "leg": "CALLER",
      "direction": "OUT",
      "sourceAddress": "10.0.0.1:5080",
      "destinationAddress": "192.0.2.1:5060",
      "record": {
        "time": "2026-12-25T03:01:42.730378+00:00",
        "source": "10.0.0.1:5080",
        "destination": "192.0.2.1:5060",
        "startLine": "SIP/2.0 100 Trying",
        "headers": {"cseq": ["100660 INVITE"]}
      }
    },
    {
      "event": "SIP_MESSAGE",
      "time": "2026-12-25T03:01:42.731000+00:00",
      "leg": "CALLER",
      "direction": "OUT",
      "sourceAddress": "10.0.0.1:5080",
      "destinationAddress": "192.0.2.1:5060",
      "record": {
        "time": "2026-12-25T03:01:42.731000+00:00",
        "source": "10.0.0.1:5080",
        "destination": "192.0.2.1:5060",
        "startLine": "SIP/2.0 200 OK",
        "headers": {"cseq": ["100660 INVITE"]}
      }
    },
    {
      "event": "SIP_MESSAGE",
      "time": "2026-12-25T03:01:42.732000+00:00",
      "leg": "AI",
      "direction": "OUT",
      "sourceAddress": "10.0.0.1:5080",
      "destinationAddress": "10.0.0.1:6060",
      "record": {
        "time": "2026-12-25T03:01:42.732000+00:00",
        "source": "10.0.0.1:5080",
        "destination": "10.0.0.1:6060",
        "startLine": "INVITE sip:8003@10.0.0.1:6060 SIP/2.0",
        "headers": {"cseq": ["1 INVITE"]}
      }
    },
    {
      "event": "SIP_MESSAGE",
      "time": "2026-12-25T03:01:42.733000+00:00",
      "leg": "AI",
      "direction": "IN",
      "sourceAddress": "10.0.0.1:6060",
      "destinationAddress": "10.0.0.1:5080",
      "record": {
        "time": "2026-12-25T03:01:42.733000+00:00",
        "source": "10.0.0.1:6060",
        "destination": "10.0.0.1:5080",
        "startLine": "SIP/2.0 200 OK",
        "headers": {"cseq": ["1 INVITE"]}
      }
    },
    {
      "event": "SIP_MESSAGE",
      "time": "2026-12-25T03:01:43.000000+00:00",
      "leg": "OTHER",
      "direction": "OUT",
      "sourceAddress": "10.0.0.1:5072",
      "destinationAddress": "198.51.100.1:5060",
      "record": {
        "time": "2026-12-25T03:01:43.000000+00:00",
        "source": "10.0.0.1:5072",
        "destination": "198.51.100.1:5060",
        "startLine": "INVITE sip:1087@198.51.100.1:5060 SIP/2.0",
        "headers": {"cseq": ["2 INVITE"]}
      }
    }
  ],
  "fsLogs": [
    {
      "time": "2026-12-25T03:01:42.728336+00:00",
      "channelId": "` + portFlowCallerChannel + `",
      "message": "switch_core_media.c:8682 AUDIO RTP [sofia/external/2123@198.51.100.1:5060] 10.0.0.1 port 20076 -> 198.51.100.1 port 10074 codec: 0 ms: 20"
    },
    {
      "time": "2026-12-25T03:01:42.728336+00:00",
      "channelId": "` + portFlowCallerChannel + `",
      "message": "switch_core_media.c:8682 AUDIO RTP [sofia/external/2123@198.51.100.1:5060] 10.0.0.1 port 20076 -> 198.51.100.1 port 10074 codec: 0 ms: 20"
    },
    {
      "time": "2026-12-25T03:01:42.731500+00:00",
      "channelId": "` + portFlowAIChannel + `",
      "message": "switch_core_media.c:8682 AUDIO RTP [sofia/external/8003] 10.0.0.1 port 20012 -> 10.0.0.1 port 26434 codec: 0 ms: 20"
    },
    {
      "time": "2026-12-25T03:01:43.100000+00:00",
      "channelId": "` + portFlowOtherChannel + `",
      "message": "switch_core_media.c:8682 AUDIO RTP [sofia/internal/1087@198.51.100.1:5060] 10.0.0.1 port 20996 -> 198.51.100.1 port 10200 codec: 0 ms: 20"
    }
  ],
  "channelLegs": {
    "` + portFlowCallerChannel + `": "CALLER",
    "` + portFlowAIChannel + `": "AI",
    "` + portFlowOtherChannel + `": "OTHER"
  },
  "warnings": ["capture warning"],
  "isTruncated": false
}`

func TestPortTraceReadsSIPAndRTPEndpoints(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/call-trace" {
			t.Errorf("path = %q, want /call-trace", r.URL.Path)
		}
		if got := r.URL.Query().Get("callId"); got != "01a2ab25-acda-711c-b808-8b3fb4aa9739" {
			t.Errorf("callId = %q", got)
		}
		_, _ = w.Write([]byte(portFlowPayload))
	}))
	defer server.Close()

	flow, err := NewPortTrace(server.URL).Load(context.Background(),
		uuid.MustParse("01a2ab25-acda-711c-b808-8b3fb4aa9739"))
	if err != nil {
		t.Fatal(err)
	}
	if len(flow.Rows) != 12 {
		t.Fatalf("rows = %d, want 12 (six SIP plus six RTP directions): %+v", len(flow.Rows), flow.Rows)
	}
	var invite, trying PortRow
	rtpRows := make([]PortRow, 0, 6)
	for _, row := range flow.Rows {
		switch {
		case row.Protocol == PortProtocolSIP && row.Content == "INVITE" && row.Leg == PortLegCaller:
			invite = row
		case row.Protocol == PortProtocolSIP && row.Content == "100 Trying":
			trying = row
		case row.Protocol == PortProtocolRTP:
			rtpRows = append(rtpRows, row)
		}
	}
	if invite.Leg != PortLegCaller || invite.Protocol != PortProtocolSIP ||
		invite.SourceAddress != "192.0.2.1" || invite.SourcePort != 5060 ||
		invite.DestinationAddress != "10.0.0.1" || invite.DestinationPort != 5080 ||
		invite.Direction != PortDirectionIn || !strings.Contains(invite.Note, "SIP INVITE From:") {
		t.Fatalf("INVITE row = %+v", invite)
	}
	if trying.Leg != PortLegCaller || trying.Direction != PortDirectionOut ||
		trying.SourceAddress != "10.0.0.1" || trying.DestinationAddress != "192.0.2.1" ||
		trying.Note != "SIP Status 100 Trying" {
		t.Fatalf("100 Trying row = %+v", trying)
	}
	if len(rtpRows) != 6 {
		t.Fatalf("RTP rows = %d, want six directions: %+v", len(rtpRows), flow.Rows)
	}
	callerOut := rtpRows[0]
	callerIn := rtpRows[1]
	if callerOut.Leg != PortLegCaller || callerOut.Protocol != PortProtocolRTP ||
		callerOut.Content != "RTP (PCMU/G.711U, 20ms)" || callerOut.Direction != PortDirectionOut ||
		callerOut.SourceAddress != "10.0.0.1" || callerOut.SourcePort != 20076 ||
		callerOut.DestinationAddress != "198.51.100.1" || callerOut.DestinationPort != 10074 ||
		!strings.Contains(callerOut.Note, "sofia/external/2123@198.51.100.1:5060") {
		t.Fatalf("outbound RTP row = %+v", callerOut)
	}
	if callerIn.Leg != PortLegCaller || callerIn.Direction != PortDirectionIn ||
		callerIn.SourceAddress != "198.51.100.1" || callerIn.SourcePort != 10074 ||
		callerIn.DestinationAddress != "10.0.0.1" || callerIn.DestinationPort != 20076 {
		t.Fatalf("inbound RTP row = %+v", callerIn)
	}
	if rtpRows[2].Leg != PortLegAI || rtpRows[4].Leg != PortLegOther {
		t.Fatalf("RTP legs = %q, %q, want AI and OTHER: %+v", rtpRows[2].Leg, rtpRows[4].Leg, rtpRows)
	}
	// The RTP log times precede the captured 2xx responses (clock skew), so
	// each leg's media rows are placed after its SIP answer.
	callerAnswered := time.Date(2026, 12, 25, 3, 1, 42, 731000000, time.UTC)
	aiAnswered := time.Date(2026, 12, 25, 3, 1, 42, 733000000, time.UTC)
	if !callerOut.OccurredAt.Equal(callerAnswered) || !callerIn.OccurredAt.Equal(callerAnswered) {
		t.Fatalf("caller RTP times = %v, %v, want %v", callerOut.OccurredAt, callerIn.OccurredAt, callerAnswered)
	}
	if !rtpRows[2].OccurredAt.Equal(aiAnswered) || !rtpRows[3].OccurredAt.Equal(aiAnswered) {
		t.Fatalf("AI RTP times = %v, %v, want %v", rtpRows[2].OccurredAt, rtpRows[3].OccurredAt, aiAnswered)
	}
	position := map[string]int{}
	for index, row := range flow.Rows {
		key := row.Leg + "|" + row.Protocol + "|" + row.Direction + "|" + row.Content
		if _, exists := position[key]; !exists {
			position[key] = index
		}
	}
	order := []string{
		"CALLER|SIP|IN|INVITE",
		"CALLER|SIP|OUT|100 Trying",
		"CALLER|SIP|OUT|200 OK",
		"CALLER|RTP|OUT|RTP (PCMU/G.711U, 20ms)",
		"AI|SIP|OUT|INVITE",
		"AI|SIP|IN|200 OK",
		"AI|RTP|OUT|RTP (PCMU/G.711U, 20ms)",
		"OTHER|SIP|OUT|INVITE",
		"OTHER|RTP|OUT|RTP (PCMU/G.711U, 20ms)",
	}
	for i := 1; i < len(order); i++ {
		if position[order[i-1]] >= position[order[i]] {
			t.Fatalf("row order = %v, want %s before %s", position, order[i-1], order[i])
		}
	}
	if len(flow.Warnings) != 1 || flow.Warnings[0] != "capture warning" {
		t.Fatalf("warnings = %v", flow.Warnings)
	}
}

func TestPortTracePlacesRowsWithoutTimeLast(t *testing.T) {
	t.Parallel()
	payload := `{
	  "events": [
	    {
	      "event": "SIP_MESSAGE",
	      "leg": "CALLER",
	      "direction": "IN",
	      "sourceAddress": "192.0.2.1:5060",
	      "destinationAddress": "10.0.0.1:5080",
	      "record": {
	        "source": "192.0.2.1:5060",
	        "destination": "10.0.0.1:5080",
	        "startLine": "INVITE sip:1 SIP/2.0",
	        "headers": {"cseq": ["1 INVITE"]}
	      }
	    },
	    {
	      "event": "SIP_MESSAGE",
	      "time": "2026-12-25T03:01:42.729237+00:00",
	      "leg": "CALLER",
	      "direction": "IN",
	      "sourceAddress": "192.0.2.1:5060",
	      "destinationAddress": "10.0.0.1:5080",
	      "record": {
	        "time": "2026-12-25T03:01:42.729237+00:00",
	        "source": "192.0.2.1:5060",
	        "destination": "10.0.0.1:5080",
	        "startLine": "INVITE sip:1 SIP/2.0",
	        "headers": {"cseq": ["2 INVITE"]}
	      }
	    }
	  ],
	  "fsLogs": [],
	  "warnings": []
	}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(payload))
	}))
	defer server.Close()
	flow, err := NewPortTrace(server.URL).Load(context.Background(), uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	if len(flow.Rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(flow.Rows))
	}
	if flow.Rows[0].OccurredAt.IsZero() || !flow.Rows[1].OccurredAt.IsZero() {
		t.Fatalf("zero-time row should sort last: %+v", flow.Rows)
	}
	if len(flow.Warnings) != 1 || !strings.Contains(flow.Warnings[0], "缺少有效时间") {
		t.Fatalf("warnings = %v, want missing-time warning", flow.Warnings)
	}
}

func TestPortTraceOrdersRTPAfterLegACKAndKeepsBackgroundNote(t *testing.T) {
	t.Parallel()
	payload := `{
	  "events": [
	    {"event":"SIP_MESSAGE","time":"2026-12-25T03:01:42.729000+00:00","leg":"CALLER","direction":"IN",
	     "record":{"time":"2026-12-25T03:01:42.729000+00:00","source":"192.0.2.1:5060","destination":"10.0.0.1:5080",
	       "startLine":"INVITE sip:8003@10.0.0.1:5080 SIP/2.0","headers":{"cseq":["1 INVITE"]}}},
	    {"event":"SIP_MESSAGE","time":"2026-12-25T03:01:42.731000+00:00","leg":"CALLER","direction":"OUT",
	     "record":{"time":"2026-12-25T03:01:42.731000+00:00","source":"10.0.0.1:5080","destination":"192.0.2.1:5060",
	       "startLine":"SIP/2.0 200 OK","headers":{"cseq":["1 INVITE"]}}},
	    {"event":"SIP_MESSAGE","time":"2026-12-25T03:01:42.732000+00:00","leg":"AI","direction":"OUT",
	     "record":{"time":"2026-12-25T03:01:42.732000+00:00","source":"10.0.0.1:5080","destination":"10.0.0.1:6060",
	       "startLine":"INVITE sip:8003@10.0.0.1:6060 SIP/2.0","headers":{"cseq":["1 INVITE"]}}},
	    {"event":"SIP_MESSAGE","time":"2026-12-25T03:01:42.733000+00:00","leg":"AI","direction":"IN",
	     "record":{"time":"2026-12-25T03:01:42.733000+00:00","source":"10.0.0.1:6060","destination":"10.0.0.1:5080",
	       "startLine":"SIP/2.0 200 OK","headers":{"cseq":["1 INVITE"]}}},
	    {"event":"SIP_MESSAGE","time":"2026-12-25T03:01:42.734000+00:00","leg":"AI","direction":"OUT",
	     "record":{"time":"2026-12-25T03:01:42.734000+00:00","source":"10.0.0.1:5080","destination":"10.0.0.1:6060",
	       "startLine":"ACK sip:aicc@10.0.0.1:6060 SIP/2.0","headers":{"cseq":["1 ACK"]}}},
	    {"event":"SIP_MESSAGE","time":"2026-12-25T03:01:42.735000+00:00","leg":"CALLER","direction":"IN",
	     "record":{"time":"2026-12-25T03:01:42.735000+00:00","source":"192.0.2.1:5060","destination":"10.0.0.1:5080",
	       "startLine":"ACK sip:8003@10.0.0.1:5080 SIP/2.0","headers":{"cseq":["1 ACK"]}}},
	    {"event":"SIP_MESSAGE","time":"2026-12-25T03:01:42.736000+00:00","leg":"OTHER","direction":"OUT",
	     "background":true,"backgroundNote":"【全局心跳】FreeSWITCH 每 30 秒探测 AI UAS 的 SIP OPTIONS（非本通话信令）",
	     "record":{"time":"2026-12-25T03:01:42.736000+00:00","source":"10.0.0.1:5080","destination":"10.0.0.1:6060",
	       "startLine":"OPTIONS sip:10.0.0.1:6060;transport=udp SIP/2.0","headers":{"cseq":["7 OPTIONS"]}}}
	  ],
	  "fsLogs": [
	    {"time":"2026-12-25T03:01:42.728000+00:00","channelId":"` + portFlowCallerChannel + `",
	     "message":"AUDIO RTP [sofia/external/2123@192.0.2.1:5060] 10.0.0.1 port 20076 -> 192.0.2.1 port 10074 codec: 0 ms: 20"},
	    {"time":"2026-12-25T03:01:42.731500+00:00","channelId":"` + portFlowAIChannel + `",
	     "message":"AUDIO RTP [sofia/external/8003] 10.0.0.1 port 20012 -> 10.0.0.1 port 26434 codec: 0 ms: 20"}
	  ],
	  "channelLegs": {"` + portFlowCallerChannel + `":"CALLER","` + portFlowAIChannel + `":"AI"},
	  "warnings": [], "isTruncated": false
	}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(payload))
	}))
	defer server.Close()
	flow, err := NewPortTrace(server.URL).Load(context.Background(), uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	position := map[string]int{}
	var heartbeat PortRow
	for index, row := range flow.Rows {
		key := row.Leg + "|" + row.Protocol + "|" + row.Direction + "|" + row.Content
		if _, exists := position[key]; !exists {
			position[key] = index
		}
		if row.Protocol == PortProtocolSIP && row.Content == "OPTIONS" {
			heartbeat = row
		}
	}
	if position["AI|SIP|OUT|ACK"] >= position["AI|RTP|OUT|RTP (PCMU/G.711U, 20ms)"] {
		t.Fatalf("AI RTP must follow AI ACK: %v", position)
	}
	if position["CALLER|SIP|IN|ACK"] >= position["CALLER|RTP|OUT|RTP (PCMU/G.711U, 20ms)"] {
		t.Fatalf("caller RTP must follow caller ACK: %v", position)
	}
	if heartbeat.Leg != PortLegOther || !strings.Contains(heartbeat.Note, "全局心跳") ||
		!strings.Contains(heartbeat.Note, "非本通话信令") {
		t.Fatalf("heartbeat row = %+v", heartbeat)
	}
}

func TestPortTraceWithoutConfigurationIsAnEmptyWarning(t *testing.T) {
	t.Parallel()
	flow, err := NewPortTrace("").Load(context.Background(), uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	if len(flow.Rows) != 0 || len(flow.Warnings) == 0 {
		t.Fatalf("flow = %+v, want empty rows with a warning", flow)
	}
}

func TestPortTraceReportsAnUnavailableViewer(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "busy", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	if _, err := NewPortTrace(server.URL).Load(context.Background(), uuid.New()); err == nil {
		t.Fatal("503 should be an error, not an empty success")
	}
}
