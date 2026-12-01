import { afterEach, describe, expect, it, vi } from 'vitest'

import { ApiError, NetworkError, request } from './api'
import { diagnostic, diagnosticRoute } from './diagnostics'
import { connectEvents } from './events'

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('request diagnostics', () => {
  it('correlates an HTTP refusal without logging its content or credentials', async () => {
    const logged = vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({
      error: { code: 'SWITCH_DOWN', message: 'private response sentinel' },
    }), { status: 503, headers: { 'X-Request-ID': 'request-123' } })))

    await expect(request('/calls/019a0000-0000-7000-8000-000000000221/hangup?secret=query-sentinel', {
      method: 'POST', headers: { Authorization: 'Bearer credential-sentinel' },
      body: JSON.stringify({ password: 'body-sentinel' }),
    })).rejects.toBeInstanceOf(ApiError)

    expect(logged).toHaveBeenCalledOnce()
    expect(logged).toHaveBeenCalledWith('[aicc]', 'HTTP_REQUEST_FAILED', expect.objectContaining({
      method: 'POST', route: '/calls/:id/hangup', requestId: 'request-123', status: 503,
    }))
    expect(JSON.stringify(logged.mock.calls)).not.toMatch(/sentinel|019a0000/)
  })

  it('retains the same parse exception and response identity', async () => {
    const logged = vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.stubGlobal('fetch', vi.fn(async () => new Response('private-invalid-json', {
      status: 200, headers: { 'X-Request-ID': 'request-parse' },
    })))
    await expect(request('/auth/me')).rejects.toBeInstanceOf(SyntaxError)
    expect(logged).toHaveBeenCalledWith('[aicc]', 'HTTP_PARSE_ERROR', expect.objectContaining({ requestId: 'request-parse' }))
    expect(JSON.stringify(logged.mock.calls)).not.toContain('private-invalid-json')
  })

  it('leaves cancellation alone and distinguishes a network failure', async () => {
    const logged = vi.spyOn(console, 'error').mockImplementation(() => {})
    const abort = new DOMException('private abort', 'AbortError')
    vi.stubGlobal('fetch', vi.fn(async () => { throw abort }))
    await expect(request('/auth/me')).rejects.toBe(abort)
    expect(logged).not.toHaveBeenCalled()

    vi.stubGlobal('fetch', vi.fn(async () => { throw new TypeError('private network content') }))
    await expect(request('/auth/me')).rejects.toBeInstanceOf(NetworkError)
    expect(logged).toHaveBeenCalledWith('[aicc]', 'HTTP_NETWORK_ERROR', { method: 'GET', route: '/auth/me' })
  })

  it('does not turn a console failure into a request failure and leaves 204 quiet', async () => {
    vi.spyOn(console, 'error').mockImplementation(() => { throw new Error('broken console') })
    vi.stubGlobal('fetch', vi.fn(async () => new Response('{}', { status: 503 })))
    await expect(request('/auth/me')).rejects.toBeInstanceOf(ApiError)
    vi.stubGlobal('fetch', vi.fn(async () => new Response(null, { status: 204 })))
    await expect(request('/auth/me')).resolves.toBeUndefined()
  })

  it('bounds fields and removes dynamic path values and query strings', () => {
    const logged = vi.spyOn(console, 'debug').mockImplementation(() => {})
    diagnostic('TEST', { value: 'x'.repeat(1024) })
    expect(logged.mock.calls[0][2]).toEqual({ value: 'x'.repeat(256) })
    expect(diagnosticRoute('/contacts/+8613800138000?secret=value')).toBe('/contacts/:id')
  })
})

describe('stream diagnostics', () => {
  it('preserves delivery, reset and close while logging only event identity', () => {
    const debug = vi.spyOn(console, 'debug').mockImplementation(() => {})
    const failures = vi.spyOn(console, 'error').mockImplementation(() => {})
    const source = new EventTarget()
    const closed = vi.fn()
    vi.stubGlobal('EventSource', vi.fn(function createEventSource() {
      return Object.assign(source, { readyState: 1, close: closed })
    }))
    const delivered = vi.fn()
    const reset = vi.fn()
    const close = connectEvents({ onEvent: delivered, onReset: reset })
    const released = {
      type: 'PARTY_RELEASED', seq: 42, callId: 'call-test',
      payload: { transcript: 'private-sentinel' },
    }
    source.dispatchEvent(new MessageEvent('PARTY_RELEASED', { data: JSON.stringify(released) }))
    source.dispatchEvent(new MessageEvent('SYSTEM_RESET', { data: JSON.stringify({ type: 'SYSTEM_RESET' }) }))
    source.dispatchEvent(new MessageEvent('message', { data: 'private-invalid-json' }))
    expect(delivered).toHaveBeenCalledTimes(2)
    expect(delivered).toHaveBeenCalledWith(released)
    expect(reset).toHaveBeenCalledOnce()
    expect(debug).toHaveBeenCalledWith('[aicc]', 'SSE_CALL_EVENT_RECEIVED', {
      eventType: 'PARTY_RELEASED', seq: 42, callId: 'call-test',
    })
    expect(JSON.stringify(debug.mock.calls)).not.toContain('private-sentinel')
    expect(JSON.stringify(failures.mock.calls)).not.toContain('private-invalid-json')
    close()
    expect(closed).toHaveBeenCalledOnce()
  })
})
