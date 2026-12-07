// SPDX-License-Identifier: Apache-2.0

package provider

import "testing"

func TestQwenCatalogOffersBothRealtimeModels(t *testing.T) {
	profile := QwenProfile()
	catalog := CatalogFor(profile, true)
	if catalog.Provider != NameQwen || !catalog.SearchAvailable {
		t.Fatalf("catalog = %+v", catalog)
	}
	if len(catalog.Models) != 2 {
		t.Fatalf("models = %d, want 2", len(catalog.Models))
	}
	for _, id := range []string{qwenFlash, qwenPlus} {
		if !ModelSupported(profile, id) {
			t.Errorf("model %q is not supported", id)
		}
		if !SupportsSmartTurn(profile, id) || !SupportsSearch(profile, id) {
			t.Errorf("model %q lacks smart turn or search", id)
		}
	}
	if !VoiceSupported(profile, qwenFlash, "longanqian_v3.1") {
		t.Error("the default qwen voice is not offered")
	}
	if VoiceSupported(profile, qwenFlash, "not-a-voice") {
		t.Error("an unknown voice is accepted")
	}
	if ModelSupported(profile, "qwen-audio-3.1-realtime-turbo") {
		t.Error("an unknown model is accepted")
	}
}

func TestQwenCatalogSearchFollowsTheDeployment(t *testing.T) {
	if CatalogFor(QwenProfile(), false).SearchAvailable {
		t.Error("search is available while the deployment turned it off")
	}
}
