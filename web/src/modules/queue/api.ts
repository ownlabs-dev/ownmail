import { encodeSegment, request } from '../../shared/api/index.ts'

// What GET /api/mail/queue says: mail waiting to be sent, never its content.
export type QueuedRecipient = {
  address: string
  domain: string
  attempts: number
  next_try: string
  // What the receiving server answered last, or what went wrong; '' before the first attempt.
  last_answer: string
}

export type QueuedMessage = {
  id: string
  // '' for a delivery report of this server.
  sender: string
  // The domain of this server it comes from; '' for forwarded mail and delivery reports.
  sender_domain: string
  queued: string
  size: number
  recipients: QueuedRecipient[]
}

export type QueueList = { messages: QueuedMessage[]; total: number }
export type QueueRetried = { messages: number; recipients: number }

export const queueKey = ['queue', 'list'] as const

export async function listQueue(): Promise<QueueList> {
  const data = await request<QueueList>('/mail/queue')
  return { messages: (data.messages ?? []).map((m) => ({ ...m, recipients: m.recipients ?? [] })), total: data.total ?? 0 }
}

export const retryQueued = (id: string) => request<QueueRetried>(`/mail/queue/${encodeSegment(id)}/retry`, { method: 'POST' })

export const retryQueueDomain = (domain: string) => request<QueueRetried>('/mail/queue/retry-domain', { method: 'POST', body: { domain } })

export const removeQueued = (id: string, bounce: boolean) =>
  request<void>(`/mail/queue/${encodeSegment(id)}/remove`, { method: 'POST', body: { bounce } })
