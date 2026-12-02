// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/config"
	"github.com/rasonyang/ai-native-callcenter/internal/telephony"
)

type switchStub struct{}

func (switchStub) Trunks() ([]telephony.Trunk, error) {
	return []telephony.Trunk{{Name: "hotel_a", Profile: "external", Address: "sip:10.0.0.1", State: "REGED", IsUp: true}}, nil
}
func (switchStub) Registrations(profile string) ([]telephony.Registration, error) {
	if profile != "internal" {
		return nil, nil
	}
	return []telephony.Registration{{
		Profile: "internal", Extension: "1008", Agent: "NewRockTech", Contact: "sip:1008@192.168.2.218",
		IP: "58.16.55.112", Port: 29779, Transport: "udp", Status: "Registered", IsReachable: true,
	}}, nil
}

func writeSwitchPlan(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "public"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "aicc.xml"), []byte(`<include><context name="aicc">
  <extension name="aicc_internal">
    <condition field="destination_number" expression="^(10[0-9][0-9])$">
      <action application="bridge" data="user/$1@example.test"/>
    </condition>
  </extension>
  <extension name="hotel_a_rooms">
    <condition field="destination_number" expression="^81(\d{4})$">
      <action application="bridge" data="sofia/gateway/hotel_a/$1"/>
    </condition>
  </extension>
</context></include>`), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestGetSwitchMapsRegistrationsGatewaysAndDialplan(t *testing.T) {
	dir := t.TempDir()
	writeSwitchPlan(t, dir)
	srv := New(config.Config{SwitchDialplanDir: dir}, Deps{Trunks: switchStub{}})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/switch", nil)
	res := httptest.NewRecorder()
	srv.GetSwitch(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("status %d: %s", res.Code, res.Body)
	}
	var body api.SwitchSnapshot
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if len(body.Registrations) != 1 || body.Registrations[0].Extension != "1008" {
		t.Errorf("registrations = %+v", body.Registrations)
	}
	if len(body.Gateways) != 1 || body.Gateways[0].Name != "hotel_a" {
		t.Errorf("gateways = %+v", body.Gateways)
	}
	if !body.Dialplan.Available || len(body.Dialplan.Contexts) != 1 {
		t.Errorf("dialplan = %+v", body.Dialplan)
	}
}

func TestMatchSwitchNumberUsesTheDialplan(t *testing.T) {
	dir := t.TempDir()
	writeSwitchPlan(t, dir)
	srv := New(config.Config{SwitchDialplanDir: dir}, Deps{})
	body, _ := json.Marshal(api.SwitchMatchRequest{Context: "AICC", Number: "811001"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/switch/match", bytes.NewReader(body))
	res := httptest.NewRecorder()
	srv.MatchSwitchNumber(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("status %d: %s", res.Code, res.Body)
	}
	var out api.SwitchMatchResult
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if !out.Matched || out.TargetKind != api.SwitchMatchResultTargetKind("GATEWAY") || out.Target == nil || *out.Target != "hotel_a" {
		t.Errorf("match = %+v", out)
	}
}
