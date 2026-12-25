import { cleanup, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { renderWithProviders } from '@/test/harness'

import { RecordingPlayer } from './recording-player'

const AUDIO_URL = '/api/v1/recordings/recording-1/audio'

function audioResponse() {
  return {
    ok: true,
    blob: () => Promise.resolve(new Blob(['audio'], { type: 'audio/wav' })),
  } as Response
}

beforeEach(() => {
  // jsdom has no object URLs; the player only needs the name to exist.
  vi.stubGlobal('URL', {
    createObjectURL: vi.fn(() => 'blob:recording'),
    revokeObjectURL: vi.fn(),
  })
})

afterEach(() => {
  // Unmount while the object URL stub still exists; restoring it first makes
  // the player's cleanup call a browser API jsdom never had.
  cleanup()
  vi.unstubAllGlobals()
})

describe('RecordingPlayer download', () => {
  it('downloads the loaded recording after the transport controls', async () => {
    const fetchMock = vi.fn().mockResolvedValue(audioResponse())
    vi.stubGlobal('fetch', fetchMock)
    const { user } = renderWithProviders(
      <RecordingPlayer
        src={AUDIO_URL}
        durationSec={60}
        downloadName="call-call-1-recording-recording-1.wav"
      />,
    )

    const link = await screen.findByRole('link', { name: 'Download recording' })
    expect(link).toHaveAttribute('href', 'blob:recording')
    expect(link).toHaveAttribute('download', 'call-call-1-recording-recording-1.wav')
    expect(screen.getByRole('button', { name: 'Forward 10 seconds' }).nextElementSibling).toBe(link)

    // Let the click finish without asking jsdom to navigate to the blob URL.
    // Downloading must not fetch the recording again or change the play state.
    link.addEventListener('click', (event) => event.preventDefault())
    await user.click(link)
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(screen.getByRole('button', { name: 'Play' })).toBeInTheDocument()
  })

  it('shows no download control unless the page provides a filename', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(audioResponse()))
    renderWithProviders(<RecordingPlayer src={AUDIO_URL} durationSec={60} />)

    await screen.findByLabelText('Seek within the recording')
    expect(screen.queryByRole('link', { name: 'Download recording' })).not.toBeInTheDocument()
  })

  it('shows no download control when the recording could not be loaded', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: false, status: 503 } as Response))
    renderWithProviders(
      <RecordingPlayer
        src={AUDIO_URL}
        durationSec={60}
        downloadName="call-call-1-recording-recording-1.wav"
      />,
    )

    await screen.findByText('The recording could not be loaded.')
    expect(screen.queryByRole('link', { name: 'Download recording' })).not.toBeInTheDocument()
  })
})
