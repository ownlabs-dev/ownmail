import type { QueryClient } from '@tanstack/react-query'
import { renderToStaticMarkup } from 'react-dom/server'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import de from '../../shared/i18n/lang/de.json'
import { setCurrentIntl, toMessages, type Catalog } from '../../shared/i18n/messages.ts'
import { createTestQueryClient, withQuery } from '../../shared/query/testing.tsx'
import { buttonsOf, textOf } from '../../shared/testing.ts'
import { queueKey, type QueueList, type QueuedMessage } from './api.ts'
import { QueuePage } from './QueuePage.tsx'
import { destinations, summary } from './queue.ts'

const request = vi.hoisted(() => vi.fn())
vi.mock('../../shared/api/index.ts', async (original) => ({
  ...(await original<typeof import('../../shared/api/index.ts')>()),
  request,
}))

const { listQueue, removeQueued, retryQueued, retryQueueDomain } = await import('./api.ts')

const one: QueuedMessage = {
  id: 'q1',
  sender: 'alice@example.com',
  sender_domain: 'example.com',
  queued: '2026-12-01T10:00:00Z',
  size: 1200,
  recipients: [
    { address: 'bob@remote.test', domain: 'remote.test', attempts: 3, next_try: '2026-12-01T12:00:00Z', last_answer: '451 4.7.1 try again later' },
    { address: 'carol@other.test', domain: 'other.test', attempts: 1, next_try: '2026-12-01T11:00:00Z', last_answer: '' },
  ],
}
const report: QueuedMessage = {
  id: 'q2',
  sender: '',
  sender_domain: '',
  queued: '2026-12-01T10:30:00Z',
  size: 900,
  recipients: [{ address: 'dave@remote.test', domain: 'remote.test', attempts: 0, next_try: '2026-12-01T10:30:00Z', last_answer: '' }],
}

function page(list: QueueList) {
  const client: QueryClient = createTestQueryClient()
  client.setQueryData(queueKey, list)
  const html = renderToStaticMarkup(withQuery(<QueuePage />, client))
  return { html, text: textOf(html) }
}

beforeEach(() => {
  request.mockReset()
})

describe('the rules', () => {
  it('groups the waiting mail by where it goes, the most first', () => {
    expect(destinations([one, report])).toEqual([
      { domain: 'remote.test', messages: 2, lastAnswer: '451 4.7.1 try again later' },
      { domain: 'other.test', messages: 1, lastAnswer: '' },
    ])
  })

  it('sums up a message by its recipients', () => {
    expect(summary(one)).toEqual({ attempts: 3, nextTry: '2026-12-01T11:00:00Z', lastAnswer: '451 4.7.1 try again later' })
    expect(summary(report)).toEqual({ attempts: 0, nextTry: '2026-12-01T10:30:00Z', lastAnswer: '' })
  })
})

describe('the outgoing mail page', () => {
  it('shows who sent what to whom, since when and the last answer, never content', () => {
    const { html, text } = page({ messages: [one, report], total: 2 })
    expect(html).toContain('<h1>Outgoing mail</h1>')
    expect(text).toContain('From alice@example.com')
    expect(text).toContain('To bob@remote.test and carol@other.test')
    expect(text).toContain('Last answer: 451 4.7.1 try again later')
    expect(text).toContain('From this mail server (a delivery report)')
    expect(text).toContain('Not tried yet.')
    expect(text).toContain('2 messages waiting')
    expect(text).toContain('2 messages, the oldest first.')
    expect(buttonsOf(html)).toEqual(['Try all again now', 'Try all again now', 'Try again now', 'Remove', 'Try again now', 'Remove'])
    expect(html).toContain('<span class="visually-hidden"> to remote.test</span>')
    expect(html).not.toContain('1200')
  })

  it('says when only the oldest are shown', () => {
    expect(page({ messages: [one], total: 1200 }).text).toContain('The oldest 1 of 1,200.')
  })

  it('says when nothing waits', () => {
    expect(page({ messages: [], total: 0 }).text).toContain('Nothing is waiting')
  })
})

describe('the server', () => {
  it('is asked the right way', async () => {
    request.mockResolvedValue({ messages: null, total: 0 })
    expect(await listQueue()).toEqual({ messages: [], total: 0 })
    expect(request).toHaveBeenLastCalledWith('/mail/queue')
    request.mockResolvedValue({})
    await retryQueued('q/1')
    expect(request).toHaveBeenLastCalledWith('/mail/queue/q%2F1/retry', { method: 'POST' })
    await retryQueueDomain('remote.test')
    expect(request).toHaveBeenLastCalledWith('/mail/queue/retry-domain', { method: 'POST', body: { domain: 'remote.test' } })
    await removeQueued('q1', true)
    expect(request).toHaveBeenLastCalledWith('/mail/queue/q1/remove', { method: 'POST', body: { bounce: true } })
  })
})

describe('in German', () => {
  afterEach(() => {
    setCurrentIntl('en', {})
  })

  it('speaks German', () => {
    setCurrentIntl('de', toMessages(de as Catalog))
    const { html, text } = page({ messages: [one], total: 1 })
    expect(html).toContain('<h1>Ausgehende Mails</h1>')
    expect(text).toContain('Von alice@example.com')
    expect(text).toContain('An bob@remote.test und carol@other.test')
  })
})
