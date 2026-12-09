// The rules of the outgoing mail page, without React (queue.test.ts).
import type { QueuedMessage } from './api.ts'

export type Destination = { domain: string; messages: number; lastAnswer: string }

/** The recipient domains mail waits for, the most messages first, each with an answer its servers gave. */
export function destinations(messages: QueuedMessage[]): Destination[] {
  const by = new Map<string, Destination>()
  for (const message of messages) {
    for (const domain of new Set(message.recipients.map((r) => r.domain))) {
      const d = by.get(domain) ?? { domain, messages: 0, lastAnswer: '' }
      d.messages++
      if (!d.lastAnswer) d.lastAnswer = message.recipients.find((r) => r.domain === domain && r.last_answer)?.last_answer ?? ''
      by.set(domain, d)
    }
  }
  return [...by.values()].sort((a, b) => b.messages - a.messages || a.domain.localeCompare(b.domain))
}

export type Summary = { attempts: number; nextTry: string | null; lastAnswer: string }

/** One line about a message: the most attempts of a recipient, the earliest next try, the last answer given. */
export function summary(message: QueuedMessage): Summary {
  let attempts = 0
  let nextTry: string | null = null
  let lastAnswer = ''
  for (const r of message.recipients) {
    attempts = Math.max(attempts, r.attempts)
    if (!nextTry || Date.parse(r.next_try) < Date.parse(nextTry)) nextTry = r.next_try
    if (!lastAnswer && r.last_answer) lastAnswer = r.last_answer
  }
  return { attempts, nextTry, lastAnswer }
}
