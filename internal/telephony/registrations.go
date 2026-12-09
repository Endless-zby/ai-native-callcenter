// SPDX-License-Identifier: Apache-2.0

package telephony

import (
	"fmt"
	"strconv"
	"strings"
)

// Registration is one endpoint the switch currently knows about.
type Registration struct {
	// Profile is the sofia profile the registration arrived on.
	Profile string
	// Extension is the user part of the registered AOR.
	Extension  string
	AuthUser   string
	Agent      string
	Contact    string
	Host       string
	IP         string
	Port       int
	Transport  string
	Status     string
	ExpiresAt  string
	PingStatus string
	// IsReachable reports whether the endpoint answers the switch's keepalive.
	// A registration that stops answering is the failure that matters: a
	// crashed browser tab still looks registered.
	IsReachable bool
}

// Registrations asks the switch which endpoints are registered right now.
//
// Live sofia events only tell us about changes, so an application that starts
// after the phones did would believe every agent's phone is missing. This is
// the reconciliation that closes that gap, on startup and on every reconnect.
func (a *Adapter) Registrations(profile string) ([]Registration, error) {
	if profile == "" {
		profile = "internal"
	}
	out, err := a.api("sofia status profile %s reg", profile)
	if err != nil {
		return nil, fmt.Errorf("list registrations: %w", err)
	}
	regs := parseRegistrations(out)
	for i := range regs {
		regs[i].Profile = profile
	}
	return regs, nil
}

// parseRegistrations reads sofia's registration listing. The format is a
// sequence of "Field: value" lines per registration, separated by rules.
func parseRegistrations(out string) []Registration {
	var (
		result  []Registration
		current *Registration
	)

	flush := func() {
		if current != nil && current.Extension != "" {
			result = append(result, *current)
		}
		current = nil
	}

	for line := range strings.SplitSeq(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "Call-ID:"):
			// Each registration block starts with its call id.
			flush()
			current = &Registration{IsReachable: true}
		case strings.HasPrefix(line, "User:"):
			if current == nil {
				current = &Registration{IsReachable: true}
			}
			user := strings.TrimSpace(strings.TrimPrefix(line, "User:"))
			if at := strings.Index(user, "@"); at > 0 {
				user = user[:at]
			}
			current.Extension = user
		case strings.HasPrefix(line, "Ping-Status:"):
			if current != nil {
				status := strings.TrimSpace(strings.TrimPrefix(line, "Ping-Status:"))
				current.PingStatus = status
				// Sofia reports Reachable, Unreachable, or nothing useful when
				// pinging is disabled; only an explicit failure counts.
				current.IsReachable = !strings.EqualFold(status, "Unreachable")
			}
		case strings.HasPrefix(line, "Agent:"):
			if current != nil {
				current.Agent = strings.TrimSpace(strings.TrimPrefix(line, "Agent:"))
			}
		case strings.HasPrefix(line, "Contact:"):
			if current != nil {
				current.Contact = strings.TrimSpace(strings.TrimPrefix(line, "Contact:"))
				current.Transport = transportOf(current.Contact)
			}
		case strings.HasPrefix(line, "Host:"):
			if current != nil {
				current.Host = strings.TrimSpace(strings.TrimPrefix(line, "Host:"))
			}
		case strings.HasPrefix(line, "IP:"):
			if current != nil {
				current.IP = strings.TrimSpace(strings.TrimPrefix(line, "IP:"))
			}
		case strings.HasPrefix(line, "Port:"):
			if current != nil {
				current.Port, _ = strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "Port:")))
			}
		case strings.HasPrefix(line, "Auth-User:"):
			if current != nil {
				current.AuthUser = strings.TrimSpace(strings.TrimPrefix(line, "Auth-User:"))
			}
		case strings.HasPrefix(line, "Status:"):
			if current != nil {
				current.Status = strings.TrimSpace(strings.TrimPrefix(line, "Status:"))
			}
		case strings.HasPrefix(line, "EXP("):
			if current != nil {
				if end := strings.Index(line, ")"); end > 4 {
					current.ExpiresAt = strings.TrimSpace(line[4:end])
				}
			}
		}
	}
	flush()
	return result
}

// transportOf says which SIP transport the Contact names. A WebSocket contact
// is the browser phone; an empty value means the switch's UDP default.
func transportOf(contact string) string {
	lower := strings.ToLower(contact)
	for _, transport := range []string{"wss", "ws", "tcp", "tls", "udp"} {
		if strings.Contains(lower, "transport="+transport) {
			return transport
		}
	}
	return ""
}
