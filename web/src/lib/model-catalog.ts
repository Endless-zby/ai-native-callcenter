/**
 * Models and voices the flow editor offers.
 *
 * The server is the authority on what a deployment runs; these entries mirror
 * the qwen catalog it validates at publish. A model is named in full, never
 * by a short alias, because the same id is sent on the wire.
 */
export interface VoiceInfo {
  id: string
  name: string
  gender: 'female' | 'male'
}

export interface ModelInfo {
  id: string
  displayName: string
  voices: VoiceInfo[]
  supportsSmartTurn: boolean
  supportsSearch: boolean
}

export interface ModelVendor {
  id: string
  name: string
  models: ModelInfo[]
}

const QWEN_VOICES: VoiceInfo[] = [
  { id: 'longanqian_v3.1', name: '龙安千', gender: 'female' },
  { id: 'longanlingxin_v3.1', name: '龙安灵心', gender: 'female' },
  { id: 'longanhuan_v3.1', name: '龙安欢', gender: 'female' },
  { id: 'longanfengyue_v3.1', name: '龙安风悦', gender: 'female' },
  { id: 'xunanchuan_v3.1', name: '许南川', gender: 'male' },
]

export const MODEL_VENDORS: ModelVendor[] = [
  {
    id: 'qwen',
    name: '千问',
    models: [
      {
        id: 'qwen-audio-3.1-realtime-flash',
        displayName: 'Qwen-Audio 3.1 Realtime Flash',
        voices: QWEN_VOICES,
        supportsSmartTurn: true,
        supportsSearch: true,
      },
      {
        id: 'qwen-audio-3.1-realtime-plus',
        displayName: 'Qwen-Audio 3.1 Realtime Plus',
        voices: QWEN_VOICES,
        supportsSmartTurn: true,
        supportsSearch: true,
      },
    ],
  },
]

export const DEFAULT_MODEL_ID = 'qwen-audio-3.1-realtime-flash'

export function modelById(id: string | undefined): ModelInfo | undefined {
  if (!id) return undefined
  for (const vendor of MODEL_VENDORS) {
    const found = vendor.models.find((model) => model.id === id)
    if (found) return found
  }
  return undefined
}

export function voicesFor(modelId: string | undefined): VoiceInfo[] {
  return modelById(modelId)?.voices ?? []
}
