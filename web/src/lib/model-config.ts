import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'

import type { components } from '@/generated/api'
import { request } from './api'

export type ModelAccount = components['schemas']['ModelAccount']
export type ModelAccountList = components['schemas']['ModelAccountList']
export type ModelAccountCreate = components['schemas']['ModelAccountCreate']
export type ModelAccountUpdate = components['schemas']['ModelAccountUpdate']
export type ModelAccountTestResult = components['schemas']['ModelAccountTestResult']
export type ModelSettings = components['schemas']['ModelSettings']
export type ModelSettingsUpdate = components['schemas']['ModelSettingsUpdate']
export type ModelTpmEventList = components['schemas']['ModelTpmEventList']
export type ModelAccountUsageHistory = components['schemas']['ModelAccountUsageHistory']

export const MODEL_CONFIG_KEY = ['model-config'] as const
export const MODEL_ACCOUNTS_KEY = [...MODEL_CONFIG_KEY, 'accounts'] as const
export const MODEL_SETTINGS_KEY = [...MODEL_CONFIG_KEY, 'settings'] as const
export const MODEL_TPM_EVENTS_KEY = [...MODEL_CONFIG_KEY, 'tpm-events'] as const
export const MODEL_USAGE_HISTORY_KEY = [...MODEL_CONFIG_KEY, 'usage-history'] as const

export const modelConfigApi = {
  accounts: () => request<ModelAccountList>('/model-accounts'),
  createAccount: (body: ModelAccountCreate) =>
    request<ModelAccount>('/model-accounts', { method: 'POST', body: JSON.stringify(body) }),
  updateAccount: (id: string, body: ModelAccountUpdate) =>
    request<ModelAccount>(`/model-accounts/${id}`, { method: 'PATCH', body: JSON.stringify(body) }),
  deleteAccount: (id: string) =>
    request<void>(`/model-accounts/${id}`, { method: 'DELETE' }),
  testAccount: (id: string) =>
    request<ModelAccountTestResult>(`/model-accounts/${id}/test`, { method: 'POST' }),
  settings: () => request<ModelSettings>('/model-settings'),
  tpmEvents: (page: number) => request<ModelTpmEventList>(`/model-tpm-events?page=${page}`),
  usageHistory: () => request<ModelAccountUsageHistory>('/model-account-usage'),
  updateSettings: (body: ModelSettingsUpdate) =>
    request<ModelSettings>('/model-settings', { method: 'PUT', body: JSON.stringify(body) }),
}

export function useModelAccounts() {
  return useQuery({ queryKey: MODEL_ACCOUNTS_KEY, queryFn: modelConfigApi.accounts })
}

export function useModelSettings() {
  return useQuery({ queryKey: MODEL_SETTINGS_KEY, queryFn: modelConfigApi.settings })
}

export function useModelTpmEvents(page: number) {
  return useQuery({
    queryKey: [...MODEL_TPM_EVENTS_KEY, page],
    queryFn: () => modelConfigApi.tpmEvents(page),
  })
}

export function useModelUsageHistory() {
  return useQuery({ queryKey: MODEL_USAGE_HISTORY_KEY, queryFn: modelConfigApi.usageHistory })
}

export function useModelConfigMutations() {
  const queryClient = useQueryClient()
  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: MODEL_CONFIG_KEY })
  }
  return {
    createAccount: useMutation({ mutationFn: modelConfigApi.createAccount, onSuccess: refresh }),
    updateAccount: useMutation({
      mutationFn: ({ id, ...body }: { id: string } & ModelAccountUpdate) =>
        modelConfigApi.updateAccount(id, body),
      onSuccess: refresh,
    }),
    deleteAccount: useMutation({ mutationFn: modelConfigApi.deleteAccount, onSuccess: refresh }),
    testAccount: useMutation({ mutationFn: modelConfigApi.testAccount, onSuccess: refresh }),
    updateSettings: useMutation({ mutationFn: modelConfigApi.updateSettings, onSuccess: refresh }),
  }
}
