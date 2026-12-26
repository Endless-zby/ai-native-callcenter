// SPDX-License-Identifier: Apache-2.0

package textllm

import (
	"fmt"
	"net/url"
	"strings"
)

const compatibleModePath = "/compatible-mode/v1"

// ChatBase turns a model account's provider endpoint into the HTTP base of
// its OpenAI-compatible Chat Completions API. A realtime endpoint
// (wss://host/api-ws/v1/realtime) becomes https://host/compatible-mode/v1;
// an HTTP endpoint that already carries a path is kept.
func ChatBase(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("the chat endpoint %q is not a URL", endpoint)
	}
	switch u.Scheme {
	case "wss":
		u.Scheme = "https"
	case "ws":
		u.Scheme = "http"
	}
	if strings.Contains(u.Path, "/realtime") || u.Path == "" || u.Path == "/" {
		u.Path = compatibleModePath
	}
	u.RawQuery, u.Fragment = "", ""
	return strings.TrimSuffix(u.String(), "/"), nil
}
