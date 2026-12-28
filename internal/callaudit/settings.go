// SPDX-License-Identifier: Apache-2.0

package callaudit

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

var (
	channelCode = regexp.MustCompile(`^[0-9]{1,40}$`)
	userID      = regexp.MustCompile(`^[0-9]{1,60}_hotel_[0-9]{1,40}$`)
)

// ValidateSettings checks the notification configuration the admin page saves.
func ValidateSettings(in store.CallAuditSettings) error {
	switch in.TargetType {
	case "USER", "DEPARTMENT", "ALL":
	default:
		return fmt.Errorf("targetType must be USER, DEPARTMENT or ALL")
	}
	if in.ChannelCode != "" && !channelCode.MatchString(in.ChannelCode) {
		return fmt.Errorf("channelCode must be digits")
	}
	if in.IsNotifyEnabled && !channelCode.MatchString(in.ChannelCode) {
		return fmt.Errorf("channelCode is required when notification is enabled")
	}
	recipients := make([]string, 0, len(in.Recipients))
	seen := map[string]bool{}
	for _, raw := range in.Recipients {
		value := strings.TrimSpace(raw)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		recipients = append(recipients, value)
	}
	switch in.TargetType {
	case "ALL":
		if len(recipients) > 0 {
			return fmt.Errorf("ALL takes no recipients")
		}
	case "USER":
		if in.IsNotifyEnabled && len(recipients) == 0 {
			return fmt.Errorf("USER notification needs at least one userId")
		}
		for _, value := range recipients {
			if !userID.MatchString(value) || !strings.HasSuffix(value, "_hotel_"+in.ChannelCode) {
				return fmt.Errorf("userId %q must end with _hotel_%s", value, in.ChannelCode)
			}
		}
	case "DEPARTMENT":
		if in.IsNotifyEnabled && len(recipients) == 0 {
			return fmt.Errorf("DEPARTMENT notification needs at least one department name")
		}
		for _, value := range recipients {
			if strings.ContainsAny(value, "\r\n") {
				return fmt.Errorf("department name must be a single line")
			}
		}
	}
	return nil
}

// CleanRecipients trims and de-duplicates the recipient list.
func CleanRecipients(values []string) []string {
	out := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, raw := range values {
		value := strings.TrimSpace(raw)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}
