// SPDX-License-Identifier: Apache-2.0

package dialplan

import (
	"os"
	"path/filepath"
	"testing"
)

func writePlan(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadKeepsOrderAndClassifiesTargets(t *testing.T) {
	dir := t.TempDir()
	writePlan(t, dir, "aicc.xml", `<include><context name="aicc">
  <extension name="aicc_internal">
    <condition field="destination_number" expression="^(10[0-9][0-9])$">
      <action application="bridge" data="user/$1@example.test"/>
    </condition>
  </extension>
  <extension name="aicc_platform_number">
    <condition field="destination_number" expression="^\d{3,20}$" break="on-false"/>
    <condition field="${lua(aicc_did_route.lua ${destination_number})}" expression="^true$" break="on-false"/>
    <condition field="destination_number" expression="^(\d{3,20})$">
      <action application="transfer" data="$1 XML public"/>
    </condition>
  </extension>
  <extension name="hotel_a_rooms">
    <condition field="destination_number" expression="^81(\d{4})$">
      <action application="bridge" data="sofia/gateway/hotel_a/$1"/>
    </condition>
  </extension>
</context></include>`)
	writePlan(t, dir, "public.xml", `<include><context name="public">
  <extension name="aicc_inbound">
    <condition field="destination_number" expression="^(\d+)$">
      <action application="lua" data="aicc_inbound.lua"/>
    </condition>
  </extension>
</context></include>`)

	doc, err := Load(dir)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	rules, ok := rulesFor(doc, "aicc")
	if !ok || len(rules) != 3 {
		t.Fatalf("aicc rules = %d, %v", len(rules), ok)
	}
	if rules[0].Name != "aicc_internal" || rules[0].TargetKind != "USER" || rules[0].Target != "$1" {
		t.Errorf("first rule = %+v", rules[0])
	}
	if rules[1].Name != "aicc_platform_number" || rules[1].TargetKind != "PUBLIC" || !rules[1].IsDynamic {
		t.Errorf("platform rule = %+v", rules[1])
	}
	if rules[2].TargetKind != "GATEWAY" || rules[2].Target != "hotel_a" {
		t.Errorf("hotel rule = %+v", rules[2])
	}

	match := Match(doc, "aicc", "1008", true, nil)
	if !match.Matched || len(match.Steps) != 1 || match.TargetKind != "USER" {
		t.Errorf("1008 = %+v", match)
	}
	match = Match(doc, "aicc", "811001", true, nil)
	if !match.Matched || match.Steps[0].RuleName != "hotel_a_rooms" || match.Target != "hotel_a" {
		t.Errorf("811001 = %+v", match)
	}
	match = Match(doc, "aicc", "8888", true, map[string]bool{"8888": true})
	if !match.Matched || len(match.Steps) != 2 || match.Steps[1].Context != "public" {
		t.Errorf("8888 = %+v", match)
	}
	if match.TargetKind != "LUA" || match.Target != "aicc_inbound.lua" {
		t.Errorf("8888 target = %+v", match)
	}
}

func TestMatchReportsAnUnmountedPlan(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing directory loaded")
	}
}

func TestLoadTheRepositoryTree(t *testing.T) {
	dir := filepath.Join("..", "..", "freeswitch", "conf", "dialplan")
	if _, err := os.Stat(dir); err != nil {
		t.Skip("repository dialplan not present")
	}
	doc, err := Load(dir)
	if err != nil {
		t.Fatalf("load repository dialplan: %v", err)
	}
	var foundInternal, foundInbound bool
	for _, context := range doc.Contexts {
		for _, rule := range context.Rules {
			switch rule.Name {
			case "aicc_internal":
				foundInternal = true
				if context.Name != "aicc" || rule.TargetKind != "USER" {
					t.Errorf("aicc_internal parsed as %s/%+v", context.Name, rule)
				}
			case "aicc_inbound":
				foundInbound = true
				if context.Name != "public" {
					t.Errorf("aicc_inbound parsed under %s", context.Name)
				}
			}
		}
	}
	if !foundInternal || !foundInbound {
		t.Fatalf("repository rules missing: internal=%v inbound=%v", foundInternal, foundInbound)
	}
}
