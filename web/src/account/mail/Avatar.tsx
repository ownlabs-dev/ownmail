// A coloured circle with initials, for a sender or a contact. The colour follows the address, so one person
// keeps theirs.
export function Avatar({ name, seed, size }: { name: string; seed?: string; size?: 'large' }) {
  const letters =
    name
      .replace(/[^\p{L}\p{N} ]/gu, ' ')
      .trim()
      .split(/\s+/)
      .slice(0, 2)
      .map((w) => w[0]?.toUpperCase() ?? '')
      .join('') || '?'
  let hash = 0
  for (const c of seed || name) hash = (hash * 31 + c.charCodeAt(0)) >>> 0
  return (
    <span className="mail-avatar" data-hue={hash % 8} data-size={size} aria-hidden="true">
      {letters}
    </span>
  )
}
