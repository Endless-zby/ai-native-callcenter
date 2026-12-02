// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/dialplan"
	"github.com/rasonyang/ai-native-callcenter/internal/telephony"
)

var switchNumberPattern = regexp.MustCompile(`^[0-9]{3,20}$`)

// GetSwitch is the read-only SIP view: what is registered, which gateways the
// switch holds, and the static dialplan the deployment loads. Nothing here
// writes to the switch; the dialplan is read from the read-only mount the
// deployment gives the application.
func (s *Server) GetSwitch(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	out := api.SwitchSnapshot{
		GeneratedAt:   now,
		Registrations: []api.SwitchRegistration{},
		Gateways:      []api.SwitchGateway{},
	}
	var warnings []string

	if s.trunks != nil {
		for _, profile := range []string{"internal", "external"} {
			regs, err := s.trunks.Registrations(profile)
			if err != nil {
				warnings = append(warnings, "cannot read "+profile+" registrations: "+err.Error())
				slog.WarnContext(r.Context(), "cannot read switch registrations", "profile", profile, "error", err)
				continue
			}
			for _, reg := range regs {
				out.Registrations = append(out.Registrations, switchRegistrationOf(reg))
			}
		}
		gateways, err := s.trunks.Trunks()
		if err != nil {
			warnings = append(warnings, "cannot read gateways: "+err.Error())
			slog.WarnContext(r.Context(), "cannot read switch gateways", "error", err)
		} else {
			for _, gateway := range gateways {
				out.Gateways = append(out.Gateways, switchGatewayOf(gateway))
			}
		}
	} else {
		warnings = append(warnings, "the switch reader is not configured")
	}

	doc, err := dialplan.LoadDirs(s.cfg.SwitchDialplanDir, s.cfg.SwitchDialplanSiteDir)
	out.Dialplan = switchDialplanOf(doc, err)
	if err != nil && !errors.Is(err, dialplan.ErrUnavailable) {
		warnings = append(warnings, "cannot read dialplan: "+err.Error())
	}
	if len(warnings) > 0 {
		out.Warnings = &warnings
	}
	writeJSON(w, http.StatusOK, out)
}

func switchRegistrationOf(reg telephony.Registration) api.SwitchRegistration {
	out := api.SwitchRegistration{
		Profile: reg.Profile, Extension: reg.Extension, IsReachable: reg.IsReachable,
	}
	if reg.AuthUser != "" {
		out.AuthUser = &reg.AuthUser
	}
	if reg.Agent != "" {
		out.Agent = &reg.Agent
	}
	if reg.Contact != "" {
		out.Contact = &reg.Contact
	}
	if reg.Host != "" {
		out.Host = &reg.Host
	}
	if reg.IP != "" {
		out.IP = &reg.IP
	}
	if reg.Port != 0 {
		out.Port = &reg.Port
	}
	if reg.Transport != "" {
		out.Transport = &reg.Transport
	}
	if reg.Status != "" {
		out.Status = &reg.Status
	}
	if reg.ExpiresAt != "" {
		out.ExpiresAt = &reg.ExpiresAt
	}
	if reg.PingStatus != "" {
		out.PingStatus = &reg.PingStatus
	}
	return out
}

func switchGatewayOf(gateway telephony.Trunk) api.SwitchGateway {
	out := api.SwitchGateway{
		Name: gateway.Name, Profile: gateway.Profile, State: gateway.State, IsUp: gateway.IsUp,
	}
	if gateway.Address != "" {
		out.Address = &gateway.Address
	}
	return out
}

func switchDialplanOf(doc dialplan.Document, err error) api.SwitchDialplan {
	out := api.SwitchDialplan{
		Available: err == nil,
		Source:    doc.Source,
		Contexts:  []api.SwitchDialplanContext{},
		Warnings:  append([]string{}, doc.Warnings...),
	}
	if len(doc.Files) > 0 {
		out.Files = &doc.Files
	}
	for _, context := range doc.Contexts {
		rules := make([]api.SwitchDialplanRule, 0, len(context.Rules))
		for _, rule := range context.Rules {
			conditions := make([]api.SwitchCondition, 0, len(rule.Conditions))
			for _, condition := range rule.Conditions {
				item := api.SwitchCondition{Field: condition.Field, Expression: condition.Expression}
				if condition.Break != "" {
					item.Break = &condition.Break
				}
				conditions = append(conditions, item)
			}
			actions := make([]api.SwitchAction, 0, len(rule.Actions))
			for _, action := range rule.Actions {
				actions = append(actions, api.SwitchAction{Application: action.Application, Data: action.Data})
			}
			item := api.SwitchDialplanRule{
				ID: rule.ID, File: rule.File, Name: rule.Name,
				Conditions: conditions, Actions: actions, IsDynamic: rule.IsDynamic,
				TargetKind: api.SwitchDialplanRuleTargetKind(rule.TargetKind),
			}
			if rule.Target != "" {
				item.Target = &rule.Target
			}
			rules = append(rules, item)
		}
		out.Contexts = append(out.Contexts, api.SwitchDialplanContext{Name: context.Name, Rules: rules})
	}
	if err != nil && !errors.Is(err, dialplan.ErrUnavailable) {
		out.Warnings = append(out.Warnings, err.Error())
	}
	if errors.Is(err, dialplan.ErrUnavailable) && out.Source != "" {
		out.Warnings = append(out.Warnings, "no dialplan tree is mounted at "+out.Source)
	}
	return out
}

// MatchSwitchNumber evaluates a number against the static dialplan. It never
// calls the switch: a regex match and a known-DID lookup are the only facts a
// number alone can establish.
func (s *Server) MatchSwitchNumber(w http.ResponseWriter, r *http.Request) {
	var req api.MatchSwitchNumberJSONRequestBody
	if !decode(w, r, &req) {
		return
	}
	if !switchNumberPattern.MatchString(req.Number) {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"number must be 3 to 20 digits", map[string]any{"field": "number", "rule": "NUMBER"})
		return
	}
	start := string(req.Context)
	switch start {
	case "AICC", "PUBLIC", "BOTH":
	default:
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed,
			"context must be AICC, PUBLIC or BOTH", map[string]any{"field": "context"})
		return
	}
	doc, err := dialplan.LoadDirs(s.cfg.SwitchDialplanDir, s.cfg.SwitchDialplanSiteDir)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown,
			"the dialplan is not available on this deployment", nil)
		return
	}
	known := map[string]bool{}
	if s.catalog != nil {
		dids, err := s.catalog.DIDs(r.Context())
		if err != nil {
			slog.WarnContext(r.Context(), "cannot read DIDs for number match", "error", err)
		} else {
			for _, did := range dids {
				known[did.Number] = true
			}
		}
	}
	if start == "BOTH" {
		start = "AICC"
	}
	result := dialplan.Match(doc, start, req.Number, true, known)
	writeJSON(w, http.StatusOK, switchMatchOf(result))
}

func switchMatchOf(result dialplan.MatchResult) api.SwitchMatchResult {
	out := api.SwitchMatchResult{
		Number: result.Number, Matched: result.Matched,
		TargetKind: api.SwitchMatchResultTargetKind(result.TargetKind),
		Steps:      make([]api.SwitchMatchStep, 0, len(result.Steps)),
	}
	if result.Target != "" {
		out.Target = &result.Target
	}
	if result.Note != "" {
		out.Note = &result.Note
	}
	for _, step := range result.Steps {
		item := api.SwitchMatchStep{
			Context: step.Context, RuleName: step.RuleName, File: step.File,
			TargetKind: api.SwitchMatchStepTargetKind(step.TargetKind),
		}
		if step.Captures != nil {
			item.Captures = &step.Captures
		}
		if step.Target != "" {
			item.Target = &step.Target
		}
		if step.NextContext != "" {
			item.NextContext = &step.NextContext
		}
		if step.Note != "" {
			item.Note = &step.Note
		}
		out.Steps = append(out.Steps, item)
	}
	return out
}
