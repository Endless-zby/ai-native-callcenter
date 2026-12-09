// SPDX-License-Identifier: Apache-2.0

package provider

// ModelCatalog is the model and voice vocabulary a deployment exposes to the
// flow editor. It carries no credential: the API key and endpoint stay in the
// deployment's configuration.
type ModelCatalog struct {
	Provider        string      `json:"provider"`
	ProviderName    string      `json:"providerName"`
	SearchAvailable bool        `json:"searchAvailable"`
	Models          []ModelInfo `json:"models"`
}

// ModelInfo is one selectable model and the voices it accepts. The lists are
// per model because a later model may not share them; today Qwen's 3.1
// realtime Plus and Flash accept the same union of the 3.1 TTS voice lists.
type ModelInfo struct {
	ID                string      `json:"id"`
	DisplayName       string      `json:"displayName"`
	Voices            []VoiceInfo `json:"voices"`
	SupportsSmartTurn bool        `json:"supportsSmartTurn"`
	SupportsSearch    bool        `json:"supportsSearch"`
}

// VoiceInfo is one system voice the editor offers.
type VoiceInfo struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Gender string `json:"gender"`
}

// qwenVoices is the hotel-facing Chinese subset of the official 3.1 TTS voice
// list. The realtime models accept the union of the 3.1 TTS Plus and Flash
// lists, which is much larger and includes many languages; showing all of them
// in one dropdown makes the useful hotel voices hard to find.
var qwenVoices = []VoiceInfo{
	{ID: "longanqian_v3.1", Name: "龙安千", Gender: "female"},
	{ID: "longanlingxin_v3.1", Name: "龙安灵心", Gender: "female"},
	{ID: "longanhuan_v3.1", Name: "龙安欢", Gender: "female"},
	{ID: "longanfengyue_v3.1", Name: "龙安风悦", Gender: "female"},
	{ID: "xunanchuan_v3.1", Name: "许南川", Gender: "male"},
}

const (
	qwenFlash = "qwen-audio-3.1-realtime-flash"
	qwenPlus  = "qwen-audio-3.1-realtime-plus"
)

// CatalogFor returns the models the deployment's provider exposes. Only qwen
// has a selectable model list here; another provider's catalog is its one
// configured model, with no smart-turn claim.
func CatalogFor(profile Profile, searchAvailable bool) ModelCatalog {
	if profile.Name != NameQwen {
		return ModelCatalog{
			Provider:        profile.Name,
			ProviderName:    profile.Name,
			SearchAvailable: searchAvailable && profile.AcceptsSearch,
			Models: []ModelInfo{{
				ID:          profile.Model,
				DisplayName: profile.Model,
				Voices:      []VoiceInfo{{ID: profile.Voice, Name: profile.Voice}},
			}},
		}
	}
	models := []ModelInfo{
		{
			ID:                qwenFlash,
			DisplayName:       "Qwen-Audio 3.1 Realtime Flash",
			Voices:            append([]VoiceInfo(nil), qwenVoices...),
			SupportsSmartTurn: true,
			SupportsSearch:    true,
		},
		{
			ID:                qwenPlus,
			DisplayName:       "Qwen-Audio 3.1 Realtime Plus",
			Voices:            append([]VoiceInfo(nil), qwenVoices...),
			SupportsSmartTurn: true,
			SupportsSearch:    true,
		},
	}
	return ModelCatalog{
		Provider:        NameQwen,
		ProviderName:    "千问",
		SearchAvailable: searchAvailable,
		Models:          models,
	}
}

// ModelSupported reports whether the provider exposes model. An empty model is
// the deployment default and is supported.
func ModelSupported(profile Profile, model string) bool {
	if model == "" {
		return true
	}
	for _, candidate := range CatalogFor(profile, false).Models {
		if candidate.ID == model {
			return true
		}
	}
	return false
}

// VoiceSupported reports whether voice is offered for model. An empty voice is
// the provider default and is supported.
func VoiceSupported(profile Profile, model, voice string) bool {
	if voice == "" {
		return true
	}
	for _, candidate := range CatalogFor(profile, false).Models {
		if candidate.ID == model {
			for _, offered := range candidate.Voices {
				if offered.ID == voice {
					return true
				}
			}
			return false
		}
	}
	return false
}

// SupportsSmartTurn reports whether model accepts smart_turn/smart_turn_v2.
func SupportsSmartTurn(profile Profile, model string) bool {
	for _, candidate := range CatalogFor(profile, false).Models {
		if candidate.ID == model {
			return candidate.SupportsSmartTurn
		}
	}
	return false
}

// SupportsSearch reports whether model accepts enable_search.
func SupportsSearch(profile Profile, model string) bool {
	for _, candidate := range CatalogFor(profile, false).Models {
		if candidate.ID == model {
			return candidate.SupportsSearch
		}
	}
	return false
}
