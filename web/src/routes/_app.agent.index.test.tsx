import { act, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { ReactElement } from 'react'

import { Route } from '@/routes/_app.agent.index'
import {
  CALL_ID,
  CALLER,
  callFixture,
  cdrFixture,
  contactFixture,
  openWrapUpFixture,
  todayFixture,
  installBackend,
  presenceFixture,
  renderPage,
  emitEvent,
  waitingFixture,
  AGENT_ID,
  type Backend,
} from '@/test/harness'
import {
  notAllowed,
  pendingWrite,
  recordTexts,
  removeClipboard,
  selectedText,
  stubClipboard,
  stubExecCommand,
} from '@/test/clipboard'

/**
 * The agent cockpit page. The control grid must keep six cells: the three the
 * platform can execute stay wired, the three it cannot stay visible and
 * disabled — neither silently dropped nor faked.
 */

const Cockpit = Route.options.component as () => ReactElement

afterEach(() => {
  vi.unstubAllGlobals()
})

async function renderCockpit(backend: Partial<Backend> = {}) {
  const api = installBackend(backend)
  const view = renderPage(Cockpit)
  return { api, ...view }
}

// UUIDv7, the shape the switch's calls get.
const NEXT_CALL_ID = '019a0b7c-3e21-7d4f-8a9b-2c3d4e5f6a7b'
const THIRD_CALL_ID = '019a0b7d-0f10-7a2b-9c3d-4e5f6a7b8c9d'

const onCall = { calls: [callFixture('TALKING')], presence: presenceFixture({ availability: 'ON_CALL' }) }

function mutedCall() {
  const call = callFixture('TALKING')
  call.parties[1].isMuted = true
  return call
}

describe('control grid', () => {
  // The grid used to carry a sixth, disabled key for conferencing. The product
  // does not want conferencing, so the grid offers nothing the agent cannot use.
  it('shows the five controls, every one of them enabled', async () => {
    await renderCockpit(onCall)
    const grid = await screen.findByRole('group', { name: /call controls/i })
    for (const name of [/^mute$/i, /^hold$/i, /^transfer$/i, /^keypad$/i, /hang up/i]) {
      expect(within(grid).getByRole('button', { name })).toBeEnabled()
    }
    expect(within(grid).getAllByRole('button')).toHaveLength(5)
  })

  it.each([
    ['mutes the agent', onCall.calls[0], /^mute$/i, 'mute'],
    ['unmutes once the switch reports the leg muted', mutedCall(), /^unmute$/i, 'unmute'],
    ['holds', onCall.calls[0], /^hold$/i, 'hold'],
    ['resumes a held call', callFixture('HELD'), /resume/i, 'retrieve'],
    ['hangs up', onCall.calls[0], /hang up/i, 'hangup'],
  ])('%s', async (_case, call, button, action) => {
    const { api, user } = await renderCockpit({ calls: [call] })
    const grid = await screen.findByRole('group', { name: /call controls/i })
    await user.click(within(grid).getByRole('button', { name: button }))
    await waitFor(() =>
      expect(api.commands).toContainEqual(
        expect.objectContaining({ method: 'POST', path: `/calls/${CALL_ID}/${action}` }),
      ),
    )
  })

  // One extension calling another is two people on a line, not a call being
  // handled: nowhere to pass it to and no queue to put it back into. The
  // server refuses these, so the keys must not offer them.
  it('darkens hold and transfer on a call between two extensions', async () => {
    const internal = callFixture('TALKING')
    internal.callType = 'INTERNAL'
    await renderCockpit({ calls: [internal] })
    const grid = await screen.findByRole('group', { name: /call controls/i })

    expect(within(grid).getByRole('button', { name: /^hold$/i })).toBeDisabled()
    expect(within(grid).getByRole('button', { name: /^transfer$/i })).toBeDisabled()
    // Muting yourself and hanging up still make sense on any call.
    expect(within(grid).getByRole('button', { name: /^mute$/i })).toBeEnabled()
  })

  it('sends a tone the moment a key is pressed', async () => {
    const { api, user } = await renderCockpit(onCall)
    const grid = await screen.findByRole('group', { name: /call controls/i })
    await user.click(within(grid).getByRole('button', { name: /keypad/i }))
    const pad = await screen.findByRole('dialog')
    await user.click(within(pad).getByRole('button', { name: '3' }))
    await waitFor(() =>
      expect(api.commands).toContainEqual(
        expect.objectContaining({
          method: 'POST',
          path: `/calls/${CALL_ID}/dtmf`,
          body: { digits: '3' },
        }),
      ),
    )
    // One request per key: batching them would defeat an IVR that listens for
    // one digit at a time.
    await user.click(within(pad).getByRole('button', { name: '#' }))
    await waitFor(() =>
      expect(api.commands.filter((c) => c.path.endsWith('/dtmf'))).toEqual([
        expect.objectContaining({ body: { digits: '3' } }),
        expect.objectContaining({ body: { digits: '#' } }),
      ]),
    )
  })

  it('transfers', async () => {
    const { api, user } = await renderCockpit(onCall)
    const grid = await screen.findByRole('group', { name: /call controls/i })
    await user.click(within(grid).getByRole('button', { name: /^transfer$/i }))
    const pop = await screen.findByRole('dialog')
    await user.type(within(pop).getByLabelText(/extension/i), '3002')
    await user.click(within(pop).getByRole('button', { name: /^transfer$/i }))
    await waitFor(() =>
      expect(api.commands).toContainEqual(
        expect.objectContaining({
          method: 'POST',
          path: `/calls/${CALL_ID}/transfer`,
          body: { destination: '3002' },
        }),
      ),
    )
  })
})

describe('ringing', () => {
  it('accepts', async () => {
    const { api, user } = await renderCockpit({ calls: [callFixture('RINGING')] })
    await user.click(await screen.findByRole('button', { name: /accept/i }))
    await waitFor(() =>
      expect(api.commands).toContainEqual(
        expect.objectContaining({ method: 'POST', path: `/calls/${CALL_ID}/answer` }),
      ),
    )
  })

  it('declines', async () => {
    const { api, user } = await renderCockpit({ calls: [callFixture('RINGING')] })
    await user.click(await screen.findByRole('button', { name: /decline/i }))
    await waitFor(() =>
      expect(api.commands).toContainEqual(
        expect.objectContaining({ method: 'POST', path: `/calls/${CALL_ID}/hangup` }),
      ),
    )
  })

  // A call the agent placed is not a call to answer: their own leg is DIALING
  // while the other side rings, and offering Accept there asked them to pick
  // up their own outgoing call (seen live).
  it('offers no answer on a call the agent placed', async () => {
    await renderCockpit({ calls: [placedCall()] })
    expect(await screen.findByText(/calling out/i)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /accept/i })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /hang up/i })).toBeInTheDocument()
  })

  // Until the far end is raised the call has one leg — the agent's — and the
  // number being called is on it. Reading only the other party showed the
  // agent "Unknown number" for a number they had just typed (seen live).
  it('names the number being called before the far end exists', async () => {
    await renderCockpit({ calls: [placedCall()] })
    // Both the call panel and the customer panel name it, and neither falls
    // back to "unknown".
    expect(await screen.findAllByText('1007')).toHaveLength(2)
    expect(screen.queryByText(/unknown number/i)).not.toBeInTheDocument()
  })
})

/** A call the agent placed, still dialling: only their own leg exists. */
function placedCall() {
  const call = callFixture('DIALING')
  return {
    ...call,
    callType: 'INTERNAL' as const,
    parties: [
      {
        ...call.parties[1],
        role: 'ORIGINATOR' as const,
        number: '1008',
        otherNumber: '1007',
        agentId: AGENT_ID,
      },
    ],
  }
}

/**
 * An internal call between two agents. Both parties carry an agentId, which is
 * the case the cockpit used to get wrong: it took the first party that had one
 * as "me", and the placer is listed first, so the person being rung was shown
 * the caller's leg — Calling out, Dialling, and an Answer button that answered
 * nothing. Who "I" am has to come from the session.
 */
const OTHER_AGENT_ID = '00000000-0000-4000-8000-0000000000a2'

function agentToAgentCall() {
  const call = callFixture('RINGING')
  const at = new Date().toISOString()
  return {
    ...call,
    callType: 'INTERNAL' as const,
    queue: undefined,
    parties: [
      // The one who dialled, deliberately first in the list.
      {
        partyId: '00000000-0000-4000-8000-0000000000pa',
        channelId: 'placer',
        role: 'ORIGINATOR' as const,
        state: 'DIALING' as const,
        number: '1002',
        otherNumber: '1008',
        agentId: OTHER_AGENT_ID,
        createdAt: at,
      },
      // The one being rung — the owner of the screen under test.
      {
        partyId: '00000000-0000-4000-8000-0000000000pb',
        channelId: 'callee',
        role: 'TARGET' as const,
        state: 'RINGING' as const,
        number: '1008',
        otherNumber: '1002',
        agentId: AGENT_ID,
        createdAt: at,
      },
    ],
  }
}

describe('an internal call seen from each side', () => {
  it('shows the agent being rung their own leg, not the placer\'s', async () => {
    await renderCockpit({
      calls: [agentToAgentCall()],
      presence: presenceFixture({ agentId: AGENT_ID, availability: 'ON_CALL' }),
    })
    expect(await screen.findByText(/incoming call/i)).toBeVisible()
    expect(screen.getByText(/^ringing$/i)).toBeVisible()
    expect(screen.queryByText(/^dialling$/i)).not.toBeInTheDocument()
    expect(screen.queryByText(/calling out/i)).not.toBeInTheDocument()
  })

  it('lets the one being rung accept, and answers their own call', async () => {
    const { api, user } = await renderCockpit({
      calls: [agentToAgentCall()],
      presence: presenceFixture({ agentId: AGENT_ID, availability: 'ON_CALL' }),
    })
    await user.click(await screen.findByRole('button', { name: /accept/i }))
    await waitFor(() =>
      expect(api.commands).toContainEqual(
        expect.objectContaining({ method: 'POST', path: `/calls/${CALL_ID}/answer` }),
      ),
    )
  })

  it('shows the placer that they are calling out, with nothing to answer', async () => {
    await renderCockpit({
      calls: [agentToAgentCall()],
      presence: presenceFixture({ agentId: OTHER_AGENT_ID, availability: 'ON_CALL' }),
    })
    expect(await screen.findByText(/calling out/i)).toBeVisible()
    expect(screen.getByText(/^dialling$/i)).toBeVisible()
    expect(screen.queryByRole('button', { name: /accept/i })).not.toBeInTheDocument()
  })
})

describe('dial out', () => {
  it('dials a typed number', async () => {
    const { api, user } = await renderCockpit()
    const input = await screen.findByPlaceholderText(/customer number/i)
    await user.type(input, '95011')
    await user.click(screen.getByRole('button', { name: /^dial$/i }))
    await waitFor(() =>
      expect(api.commands).toContainEqual(
        expect.objectContaining({
          method: 'POST',
          path: '/calls',
          body: { kind: 'AGENT_OUTBOUND', to: '95011' },
        }),
      ),
    )
  })

  it('composes a number on the keypad', async () => {
    const { user } = await renderCockpit()
    await user.click(await screen.findByRole('button', { name: /keypad/i }))
    const pad = await screen.findByRole('dialog')
    await user.click(within(pad).getByRole('button', { name: '4' }))
    await user.click(within(pad).getByRole('button', { name: '2' }))
    expect(screen.getByPlaceholderText(/customer number/i)).toHaveValue('42')
  })
})

describe('the rest of the cockpit', () => {
  it('shows the caller, the queue and the business data', async () => {
    await renderCockpit(onCall)
    expect(await screen.findAllByText(CALLER)).not.toHaveLength(0)
    expect(screen.getAllByText('support-zh').length).toBeGreaterThan(0)
    expect(screen.getByText('ORD-10391')).toBeInTheDocument()
  })

  it('shows the agent their own day', async () => {
    await renderCockpit({
      today: todayFixture({ callsHandled: 23, avgHandleSec: 276, avgWrapUpSec: 42, occupancyPct: 78 }),
    })
    expect(await screen.findByText('Today')).toBeInTheDocument()
    expect(await screen.findByText('23')).toBeInTheDocument()
    // Durations read as a supervisor's report would write them, unpadded.
    expect(screen.getByText('4:36')).toBeInTheDocument()
    expect(screen.getByText('91%')).toBeInTheDocument()
    expect(screen.getByText('21/23')).toBeInTheDocument()
    expect(screen.getByText('0:42')).toBeInTheDocument()
    expect(screen.getByText('78%')).toBeInTheDocument()
  })
})

describe('automatic after-call records', () => {
  it('shows the automatic empty record without a form or a completion request', async () => {
    const { api, user } = await renderCockpit({
      presence: presenceFixture({ state: 'READY', availability: 'READY' }),
      currentWrapUp: openWrapUpFixture({ isConfirmed: false, note: '' }),
    })
    expect(await screen.findByText('No note.')).toBeInTheDocument()
    expect(screen.getByText(/no manual completion is required/i)).toBeInTheDocument()
    expect(screen.queryByLabelText(/wrap-up note/i)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^done$/i })).not.toBeInTheDocument()
    await user.type(screen.getByPlaceholderText(/customer number/i), '1002')
    expect(screen.getByRole('button', { name: /^dial$/i })).toBeEnabled()
    expect(api.commands.some((command) => command.path === '/agent/wrap-up')).toBe(false)
  })

  it('shows automatic saving while the backend is retrying without asking the agent to fill anything', async () => {
    await renderCockpit({
      presence: presenceFixture({ state: 'NOT_READY', availability: 'WRAP_UP', reason: 'AFTER_CALL_WORK', wrapUpCallId: CALL_ID }),
      currentWrapUp: null,
    })
    expect(await screen.findByText(/saving the record automatically before resuming calls/i)).toBeInTheDocument()
    expect(screen.queryByLabelText(/wrap-up note/i)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /^done$/i })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^dial$/i })).toBeDisabled()
  })

  it('does not show a previous note as the new call record or use an AI draft', async () => {
    await renderCockpit({
      presence: presenceFixture({ availability: 'ON_CALL' }),
      calls: [callFixture('TALKING')],
      currentWrapUp: openWrapUpFixture({ note: 'previous customer note', draftNote: 'unused AI draft', draftGeneratedAt: new Date().toISOString() }),
    })
    await screen.findByRole('button', { name: /hang up/i })
    expect(screen.queryByText('previous customer note')).not.toBeInTheDocument()
    expect(screen.queryByText('unused AI draft')).not.toBeInTheDocument()
    expect(screen.queryByLabelText(/wrap-up note/i)).not.toBeInTheDocument()
  })

  it('keeps historical human notes readable', async () => {
    await renderCockpit({
      currentWrapUp: openWrapUpFixture({ isConfirmed: true, dispositionLabel: 'Follow-up Required', note: 'calling them back tomorrow' }),
    })
    expect(await screen.findByText('calling them back tomorrow')).toBeInTheDocument()
    expect(screen.getByText('Follow-up Required')).toBeInTheDocument()
  })
})

/**
 * My queue: the line this agent is working. The platform decides which queues
 * those are — the request carries none — and the wait turns red against the
 * queue's own promise rather than a number invented in the browser.
 */
describe('my queue', () => {
  // The queues are the rows, not the callers. An agent staffing a quiet line
  // and an agent staffing none at all both have nobody waiting; listing only
  // the waiting callers showed them the same empty card, and the second only
  // found out they were on no queue when a call never arrived.
  it('lists the queues it works, with how many are waiting in each', async () => {
    await renderCockpit({
      waiting: [
        waitingFixture({ fromNumber: '+8613700990011', queueDisplayName: 'Billing' }),
        waitingFixture({
          callId: '00000000-0000-4000-8000-0000000000w2',
          fromNumber: '+14085550166',
          queueId: '00000000-0000-4000-8000-0000000000q2',
          queueName: 'support-en',
          queueDisplayName: 'Support EN',
          joinedAt: new Date(Date.now() - 47_000).toISOString(),
        }),
      ],
    })

    const list = await screen.findByRole('list', { name: /my queue/i })
    const rows = within(list).getAllByRole('listitem')
    expect(rows).toHaveLength(2)
    expect(rows[0]).toHaveTextContent('Billing')
    expect(rows[0]).toHaveTextContent('1')
    expect(rows[1]).toHaveTextContent('Support EN')
    expect(screen.getByText('2 waiting')).toBeInTheDocument()
  })

  it('shows a queue nobody is waiting in as zero, not as an absence', async () => {
    await renderCockpit({
      waiting: [],
      staffedQueues: [
        {
          queueId: '00000000-0000-4000-8000-0000000000q1',
          name: 'support-zh',
          displayName: 'Billing',
          slaThresholdSec: 20,
        },
      ],
    })

    const list = await screen.findByRole('list', { name: /my queue/i })
    const row = within(list).getByRole('listitem')
    expect(row).toHaveTextContent('Billing')
    expect(row).toHaveTextContent('0')
    expect(screen.getByText('0 waiting')).toBeInTheDocument()
  })

  it('marks a wait past the queue\u2019s own target', async () => {
    await renderCockpit({
      waiting: [
        waitingFixture({
          slaThresholdSec: 20,
          joinedAt: new Date(Date.now() - 137_000).toISOString(),
        }),
      ],
    })
    const list = await screen.findByRole('list', { name: /my queue/i })
    const wait = within(list).getByText('02:17')
    expect(wait).toHaveStyle({ color: 'var(--state-breach)' })
  })

  it('says so when the agent is on no queue at all', async () => {
    await renderCockpit({ waiting: [], staffedQueues: [] })
    expect(await screen.findByText(/not on any queue/i)).toBeInTheDocument()
  })
})

/**
 * The caller card names the person where the book knows them. The lookup is by
 * exact number: greeting a customer by somebody else's name is worse than
 * greeting an unknown number.
 */
describe('the call id on the caller card', () => {
  // Shown short and copied whole. An agent pasting an id into a ticket that
  // silently lost sixteen characters would be quoting a call nobody can find.
  // The clipboard is set explicitly in every case: `userEvent` installs one of
  // its own, which made this suite run as if the page were always in a secure
  // context. Over plain HTTP, the default deployment, there is none (#290).
  it('shows it shortened, copies the whole uuid, and says so once the write settles', async () => {
    const { user } = await renderCockpit(onCall)
    const pending = pendingWrite()
    const writeText = stubClipboard(pending.write)
    const button = await screen.findByRole('button', { name: /copy the call id/i })

    expect(button).toHaveTextContent('00000000-0000…00c1')
    expect(button).not.toHaveTextContent(CALL_ID)
    // The whole value is on the element the pointer is already over.
    expect(button).toHaveAttribute('title', CALL_ID)

    await user.click(button)
    expect(writeText).toHaveBeenCalledWith(CALL_ID)
    expect(button).not.toHaveTextContent(/copied/i)

    pending.settle()
    await waitFor(() => expect(button).toHaveTextContent(/call id copied/i))
  })

  it('copies the whole uuid over plain HTTP', async () => {
    const { user } = await renderCockpit(onCall)
    removeClipboard()
    const commands = stubExecCommand(true)
    const button = await screen.findByRole('button', { name: /copy the call id/i })

    await user.click(button)

    expect(commands).toEqual([expect.objectContaining({ command: 'copy', selected: CALL_ID })])
    await waitFor(() => expect(button).toHaveTextContent(/call id copied/i))
  })

  it.each([
    ['the copy command is refused', () => (removeClipboard(), stubExecCommand(false))],
    ['the copy command throws', () => (removeClipboard(), stubExecCommand('throw'))],
    ['the browser refuses the write', () => stubClipboard(() => Promise.reject(notAllowed()))],
  ])('says it did not copy when %s, and selects the whole uuid', async (_, clipboard) => {
    const { user } = await renderCockpit(onCall)
    clipboard()
    const button = await screen.findByRole('button', { name: /copy the call id/i })
    const texts = recordTexts(button)

    await user.click(button)

    await waitFor(() =>
      expect(button).toHaveTextContent('Call ID not copied: press Ctrl+C (⌘C)'),
    )
    // The whole id, not the shortened rendering, is what Ctrl/Cmd+C takes.
    expect(screen.getByText(CALL_ID)).toBeInTheDocument()
    expect(selectedText()).toBe(CALL_ID)
    texts.stop()
    expect(texts.seen.some((text) => /call id copied/i.test(text))).toBe(false)
  })

  it('takes "copied" back after two seconds, and a new call clears either outcome', async () => {
    const { api, user, refetch } = await renderCockpit(onCall)
    stubClipboard(async () => {})
    const button = await screen.findByRole('button', { name: /copy the call id/i })

    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      await user.click(button)
      await waitFor(() => expect(button).toHaveTextContent(/call id copied/i))
      act(() => vi.advanceTimersByTime(1_900))
      expect(button).toHaveTextContent(/call id copied/i)
      act(() => vi.advanceTimersByTime(200))
      expect(button).not.toHaveTextContent(/copied/i)

      // A refusal stays while the agent reaches for the keys: it carries the
      // selected id, and taking it away would take the selection with it.
      removeClipboard()
      stubExecCommand(false)
      await user.click(button)
      await waitFor(() => expect(button).toHaveTextContent(/not copied/i))
      act(() => vi.advanceTimersByTime(5_000))
      expect(button).toHaveTextContent(/not copied/i)
      expect(screen.getByText(CALL_ID)).toBeInTheDocument()
    } finally {
      vi.useRealTimers()
    }

    // The next call is a new id: nothing said about the last one carries over.
    api.calls = [{ ...callFixture('TALKING'), callId: NEXT_CALL_ID }]
    await refetch()
    const next = await screen.findByRole('button', { name: /copy the call id/i })
    await waitFor(() => expect(next).toHaveAttribute('title', NEXT_CALL_ID))
    expect(next).not.toHaveTextContent(/copied/i)
    expect(screen.queryByText(CALL_ID)).toBeNull()

    stubClipboard(async () => {})
    await user.click(next)
    await waitFor(() => expect(next).toHaveTextContent(/call id copied/i))
    api.calls = [{ ...callFixture('TALKING'), callId: THIRD_CALL_ID }]
    await refetch()
    await waitFor(() => expect(next).toHaveAttribute('title', THIRD_CALL_ID))
    expect(next).not.toHaveTextContent(/copied/i)
  })

  it('says nothing about a new call when the last call\'s copy settles late', async () => {
    const { api, user, refetch } = await renderCockpit(onCall)
    const pending = pendingWrite()
    stubClipboard(pending.write)
    const button = await screen.findByRole('button', { name: /copy the call id/i })

    await user.click(button)
    api.calls = [{ ...callFixture('TALKING'), callId: NEXT_CALL_ID }]
    await refetch()
    await waitFor(() => expect(button).toHaveAttribute('title', NEXT_CALL_ID))
    await act(async () => {
      pending.settle()
      await new Promise((resolve) => setTimeout(resolve, 20))
    })
    expect(button).not.toHaveTextContent(/copied/i)
  })

  // Wrap-up is when the id gets quoted into a ticket, and by then the caller
  // has gone: a card that dropped it at the hangup would drop it exactly when
  // the agent reaches for it.
  it('keeps the id through wrap-up, after the caller has hung up', async () => {
    await renderCockpit({
      calls: [],
      contacts: [],
      myCDRs: [cdrFixture({ callId: CALL_ID, fromNumber: '+8613700990011' })],
    })

    const button = await screen.findByRole('button', { name: /copy the call id/i })
    expect(button).toHaveAttribute('title', CALL_ID)
  })

  it('says nothing when there is no call to name', async () => {
    await renderCockpit({ calls: [], contacts: [], myCDRs: [] })
    expect(await screen.findByText(/no caller identified yet/i)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /copy the call id/i })).toBeNull()
  })
})

describe('the caller card', () => {
  // The customer stays on the card after they hang up: the agent is still
  // working that call, and a card that emptied itself at the hangup would take
  // the person away mid-sentence.
  it('keeps the caller after the call ends, with when they were last spoken to', async () => {
    const contact = contactFixture({
      phoneNumber: '+8613700990011',
      lastCallAt: new Date('2026-07-30T09:12:00Z').toISOString(),
    })
    await renderCockpit({
      calls: [],
      contacts: [contact],
      myCDRs: [cdrFixture({ fromNumber: '+8613700990011' })],
    })

    expect(await screen.findByText('Zhang Wei')).toBeInTheDocument()
    expect(screen.getByText(/last contact/i)).toBeInTheDocument()
    expect(screen.getByText(/jul 30, 2026/i)).toBeInTheDocument()
  })

  it('shows the contact behind the number', async () => {
    await renderCockpit({ ...onCall, contacts: [contactFixture()] })

    expect(await screen.findByText('Zhang Wei')).toBeInTheDocument()
    expect(screen.getByText(/novanet/i)).toBeInTheDocument()
    expect(screen.getByText('VIP')).toBeInTheDocument()
    expect(screen.getByText(/prefers callbacks after 16:00/i)).toBeInTheDocument()
  })

  it('falls back to the number for a caller nobody has recorded', async () => {
    await renderCockpit({ ...onCall, contacts: [contactFixture({ phoneNumber: '+10000000000' })] })

    expect(await screen.findAllByText(CALLER)).not.toHaveLength(0)
    expect(screen.queryByText('Zhang Wei')).toBeNull()
  })
})

/**
 * The live transcript, from the cockpit rather than from the panel in
 * isolation.
 *
 * live-transcript.test.tsx renders LiveTranscript with a call id handed to it.
 * That proves the panel works; it cannot prove the cockpit gives it the right
 * call id, or that the app shell's event stream reaches it. Every other defect
 * this week lived in exactly that gap — a component that worked, wired to
 * nothing, with no test naming the connection.
 */
describe('live transcript', () => {
  it('shows the call transcript the agent is on', async () => {
    await renderCockpit({
      ...onCall,
      transcript: [
        {
          seq: 1, occurredAt: new Date().toISOString(), speaker: 'BOT', kind: 'TEXT',
          content: { text: 'Thanks for calling NovaNet' }, offsetMs: 1000, source: 'MODEL',
          utteranceId: 'u-1',
        },
      ],
    })
    expect(await screen.findByText(/thanks for calling novanet/i)).toBeInTheDocument()
  })

  it('renders a line that arrives on the event stream', async () => {
    await renderCockpit(onCall)
    // Wait until the cockpit actually has the call, not merely the panel
    // title: the panel renders before /calls/mine resolves.
    await screen.findByRole('group', { name: /call controls/i })

    emitEvent('CALL_TRANSCRIPT', {
      type: 'CALL_TRANSCRIPT',
      callId: CALL_ID,
      payload: {
        utteranceId: 'u-9', speaker: 'CUSTOMER', kind: 'TEXT', isFinal: true,
        seq: 9, text: 'my account number is 4471', source: 'ASR',
      },
    })

    expect(await screen.findByText(/my account number is 4471/i)).toBeInTheDocument()
  })

  it('asks for no transcript when there is no call', async () => {
    const { api } = await renderCockpit({ calls: [] })

    await screen.findByText('Live transcript')
    expect(api.requests.filter((r) => r.path.includes('/transcript'))).toHaveLength(0)
  })

  it('keeps the state the stream reported when a staler snapshot arrives', async () => {
    // The snapshot is a past answer: it is requested when the call id appears
    // and lands a round trip later. On a live call the server published
    // CONNECTING at tap attach and LIVE 199ms after; the snapshot was taken
    // inside that window and, on arrival, overwrote LIVE. The panel then sat
    // on "Connecting…" for the whole call with the transcript running fine
    // underneath it — which is exactly what the agent reported seeing.
    await renderCockpit({ ...onCall, transcriptState: 'CONNECTING', slowSnapshotMs: 150 })
    await screen.findByRole('group', { name: /call controls/i })

    emitEvent('CALL_TRANSCRIPTION_STATE', {
      type: 'CALL_TRANSCRIPTION_STATE',
      callId: CALL_ID,
      payload: { state: 'LIVE' },
    })
    expect(await screen.findByText(/transcribing…/i)).toBeInTheDocument()

    // The stale snapshot lands after the event and must not move it back.
    await new Promise((resolve) => setTimeout(resolve, 300))
    expect(screen.getByText(/transcribing…/i)).toBeInTheDocument()
    expect(screen.queryByText(/connecting…/i)).not.toBeInTheDocument()
  })
})
