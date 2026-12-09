import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'

import type { components } from '@/generated/api'
import { request } from './api'

export type AlertPrompt = components['schemas']['AlertPrompt']
export type AlertPromptList = components['schemas']['AlertPromptList']
export type AlertPromptWrite = components['schemas']['AlertPromptWrite']

const KEY = ['alert-prompts'] as const

export const alertPromptApi = {
  list: () => request<AlertPromptList>('/alert-prompts'),
  save: (key: string, audioBase64: string) =>
    request<AlertPrompt>(`/alert-prompts/${encodeURIComponent(key)}`, {
      method: 'PUT',
      body: JSON.stringify({ audioBase64 } satisfies AlertPromptWrite),
    }),
  remove: (key: string) =>
    request<void>(`/alert-prompts/${encodeURIComponent(key)}`, { method: 'DELETE' }),
}

export function useAlertPrompts() {
  return useQuery({ queryKey: KEY, queryFn: alertPromptApi.list })
}

export function useAlertPromptMutations() {
  const queryClient = useQueryClient()
  const invalidate = () => void queryClient.invalidateQueries({ queryKey: KEY })
  return {
    save: useMutation({
      mutationFn: ({ key, audioBase64 }: { key: string; audioBase64: string }) =>
        alertPromptApi.save(key, audioBase64),
      onSuccess: invalidate,
    }),
    remove: useMutation({
      mutationFn: (key: string) => alertPromptApi.remove(key),
      onSuccess: invalidate,
    }),
  }
}
