// SPDX-License-Identifier: Apache-2.0

package callchain

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

const portFlowPayload = `{
  "events": [
    {
      "event": "SIP_MESSAGE",
      "time": "2026-12-25T03:01:42.729237+00:00",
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
      "sourceAddress": "10.0.0.1:5080",
      "destinationAddress": "192.0.2.1:5060",
      "record": {
        "time": "2026-12-25T03:01:42.730378+00:00",
        "source": "10.0.0.1:5080",
        "destination": "192.0.2.1:5060",
        "startLine": "SIP/2.0 100 Trying",
        "headers": {"cseq": ["100660 INVITE"]}
      }
    }
  ],
  "fsLogs": [
    {
      "time": "2026-12-25T03:01:42.728336+00:00",
      "message": "switch_core_media.c:8682 AUDIO RTP [sofia/external/2123@198.51.100.1:5060] 10.0.0.1 port 20076 -> 198.51.100.1 port 10074 codec: 0 ms: 20"
    },
    {
      "time": "2026-12-25T03:01:42.728336+00:00",
      "message": "switch_core_media.c:8682 AUDIO RTP [sofia/external/2123@198.51.100.1:5060] 10.0.0.1 port 20076 -> 198.51.100.1 port 10074 codec: 0 ms: 20"
    }
  ],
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
	if len(flow.Rows) != 4 {
		t.Fatalf("rows = %d, want 4 (two SIP plus two RTP directions): %+v", len(flow.Rows), flow.Rows)
	}
	var invite, trying PortRow
	rtpRows := make([]PortRow, 0, 2)
	for _, row := range flow.Rows {
		switch {
		case row.Content == "INVITE":
			invite = row
		case row.Content == "100 Trying":
			trying = row
		case strings.HasPrefix(row.Content, "RTP ("):
			rtpRows = append(rtpRows, row)
		}
	}
	if invite.Content != "INVITE" || invite.SourcePort != 5060 || invite.DestinationPort != 5080 ||
		invite.Direction != PortDirectionOut || !strings.Contains(invite.Note, "SIP INVITE From:") {
		t.Fatalf("INVITE row = %+v", invite)
	}
	if trying.Content != "100 Trying" || trying.SourcePort != 5060 || trying.DestinationPort != 5080 ||
		trying.Direction != PortDirectionIn || trying.Note != "SIP Status 100 Trying" {
		t.Fatalf("100 Trying row = %+v", trying)
	}
	if len(rtpRows) != 2 {
		t.Fatalf("RTP rows = %d, want two directions: %+v", len(rtpRows), flow.Rows)
	}
	if rtpRows[0].Content != "RTP (PCMU/G.711U, 20ms)" ||
		rtpRows[0].Direction != PortDirectionOut || rtpRows[0].SourcePort != 20076 ||
		rtpRows[0].DestinationPort != 10074 {
		t.Fatalf("outbound RTP row = %+v", rtpRows[0])
	}
	if rtpRows[1].Direction != PortDirectionIn || rtpRows[1].SourcePort != 20076 ||
		rtpRows[1].DestinationPort != 10074 {
		t.Fatalf("inbound RTP row = %+v", rtpRows[1])
	}
	if len(flow.Warnings) != 1 || flow.Warnings[0] != "capture warning" {
		t.Fatalf("warnings = %v", flow.Warnings)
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
