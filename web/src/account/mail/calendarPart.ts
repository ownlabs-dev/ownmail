import type { BodyPart } from './jmap.ts'

// The calendar part of a message (an invitation, an answer or a cancellation as other programs send it), if it
// has one small enough to show.
export function calendarPart(attachments: BodyPart[]): BodyPart | undefined {
  return attachments.find(
    (a) => a.blobId && (a.type === 'text/calendar' || a.type === 'application/ics' || /\.ics$/i.test(a.name ?? '')) && a.size <= 1 << 20,
  )
}
