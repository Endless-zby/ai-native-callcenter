// SPDX-License-Identifier: Apache-2.0

package textllm

import (
	"testing"
)

func TestChatBaseConvertsARealtimeEndpoint(t *testing.T) {
	for _, tc := range []struct {
		endpoint string
		want     string
	}{
		{"wss://host.example/api-ws/v1/realtime", "https://host.example/compatible-mode/v1"},
		{"wss://host.example/api-ws/v1/realtime?model=qwen", "https://host.example/compatible-mode/v1"},
		{"ws://host.example", "http://host.example/compatible-mode/v1"},
		{"https://host.example/compatible-mode/v1/", "https://host.example/compatible-mode/v1"},
		{"https://host.example/custom/base", "https://host.example/custom/base"},
	} {
		got, err := ChatBase(tc.endpoint)
		if err != nil {
			t.Errorf("ChatBase(%q): %v", tc.endpoint, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ChatBase(%q) = %q, want %q", tc.endpoint, got, tc.want)
		}
	}
}

func TestChatBaseRefusesAnEndpointWithoutAHost(t *testing.T) {
	for _, endpoint := range []string{"", "host.example/api", "://bad"} {
		if _, err := ChatBase(endpoint); err == nil {
			t.Errorf("ChatBase(%q) accepted a malformed endpoint", endpoint)
		}
	}
}
