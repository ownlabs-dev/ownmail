// The mail program's icons: inline, drawn like the others (src/shared/ui/Icons.tsx), always beside a name for
// screen readers (aria-hidden here).

const common = {
  width: 18,
  height: 18,
  viewBox: '0 0 24 24',
  fill: 'none',
  stroke: 'currentColor',
  strokeWidth: 1.8,
  strokeLinecap: 'round',
  strokeLinejoin: 'round',
  'aria-hidden': true,
} as const

export const ReplyIcon = () => (
  <svg {...common}>
    <path d="M9 17 4 12l5-5" />
    <path d="M20 18v-2a4 4 0 0 0-4-4H4" />
  </svg>
)

export const ReplyAllIcon = () => (
  <svg {...common}>
    <path d="m7 17-5-5 5-5" />
    <path d="m12 17-5-5 5-5" />
    <path d="M22 18v-2a4 4 0 0 0-4-4H7" />
  </svg>
)

export const ForwardIcon = () => (
  <svg {...common}>
    <path d="m15 17 5-5-5-5" />
    <path d="M4 18v-2a4 4 0 0 1 4-4h12" />
  </svg>
)

export const ArchiveIcon = () => (
  <svg {...common}>
    <rect x="3" y="4" width="18" height="4" rx="1" />
    <path d="M5 8v10a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8M10 12h4" />
  </svg>
)

export const TrashIcon = () => (
  <svg {...common}>
    <path d="M3 6h18M8 6V4a1 1 0 0 1 1-1h6a1 1 0 0 1 1 1v2M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6M10 11v6M14 11v6" />
  </svg>
)

export const MoveIcon = () => (
  <svg {...common}>
    <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2Z" />
    <path d="m12 13 3-3M15 13v-3h-3" />
  </svg>
)

export const UnreadIcon = () => (
  <svg {...common}>
    <rect x="3" y="5" width="18" height="14" rx="2" />
    <path d="m3 7 9 6 9-6" />
  </svg>
)

export const StarIcon = ({ filled = false }: { filled?: boolean }) => (
  <svg {...common} fill={filled ? 'currentColor' : 'none'}>
    <path d="m12 3 2.8 5.7 6.2.9-4.5 4.4 1 6.2L12 17.3 6.5 20.2l1-6.2L3 9.6l6.2-.9Z" />
  </svg>
)

export const PaperclipIcon = () => (
  <svg {...common} width={14} height={14}>
    <path d="m21 11-8.5 8.5a5 5 0 0 1-7-7L14 4a3.5 3.5 0 0 1 5 5l-8.5 8.5a2 2 0 0 1-3-3L15 7" />
  </svg>
)

export const PencilIcon = () => (
  <svg {...common}>
    <path d="M12 20h9M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4Z" />
  </svg>
)

export const BackIcon = () => (
  <svg {...common}>
    <path d="m15 18-6-6 6-6" />
  </svg>
)

export const InboxIcon = () => (
  <svg {...common}>
    <path d="M22 12h-6l-2 3h-4l-2-3H2" />
    <path d="M5.5 5h13l3.5 7v6a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2v-6Z" />
  </svg>
)

export const DraftIcon = () => (
  <svg {...common}>
    <path d="M14 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9Z" />
    <path d="M14 3v6h6M8 13h8M8 17h5" />
  </svg>
)

export const SentIcon = () => (
  <svg {...common}>
    <path d="m22 2-7 20-4-9-9-4Z" />
    <path d="M22 2 11 13" />
  </svg>
)

export const JunkIcon = () => (
  <svg {...common}>
    <circle cx="12" cy="12" r="9" />
    <path d="m5.6 5.6 12.8 12.8" />
  </svg>
)

export const FolderIcon = () => (
  <svg {...common}>
    <path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2Z" />
  </svg>
)

export const CloseIcon = () => (
  <svg {...common}>
    <path d="M18 6 6 18M6 6l12 12" />
  </svg>
)

export const SearchIcon = () => (
  <svg {...common} width={16} height={16}>
    <circle cx="11" cy="11" r="7" />
    <path d="m20 20-3.5-3.5" />
  </svg>
)

export function RoleIcon({ role }: { role: string | null }) {
  switch (role) {
    case 'inbox':
      return <InboxIcon />
    case 'drafts':
      return <DraftIcon />
    case 'sent':
      return <SentIcon />
    case 'archive':
      return <ArchiveIcon />
    case 'junk':
      return <JunkIcon />
    case 'trash':
      return <TrashIcon />
  }
  return <FolderIcon />
}

// The areas of the mailbox, for the rail.
export const CalendarIcon = () => (
  <svg {...common}>
    <rect x="3.5" y="5" width="17" height="15.5" rx="2.5" />
    <path d="M8 3v4M16 3v4M3.5 10h17" />
    <path d="M8 14h2M14 14h2M8 17h2" />
  </svg>
)

export const ContactsIcon = () => (
  <svg {...common}>
    <circle cx="12" cy="9" r="3.5" />
    <path d="M5 20a7 7 0 0 1 14 0" />
  </svg>
)

export const TasksIcon = () => (
  <svg {...common}>
    <rect x="3.5" y="3.5" width="17" height="17" rx="4" />
    <path d="m8 12.5 2.75 2.75L16.5 9.5" />
  </svg>
)

export const NotesIcon = () => (
  <svg {...common}>
    <path d="M6 3.5h9l4.5 4.5v12a1 1 0 0 1-1 1H6a1 1 0 0 1-1-1v-15.5a1 1 0 0 1 1-1Z" />
    <path d="M14.5 3.5V8.5h5M8.5 12.5h7M8.5 16h5" />
  </svg>
)

export const ChevronIcon = () => (
  <svg {...common}>
    <path d="m9 6 6 6-6 6" />
  </svg>
)

export const PhoneIcon = () => (
  <svg {...common}>
    <path d="M6.5 3.5h2.5l1.5 4-2 1.5a11 11 0 0 0 6.5 6.5l1.5-2 4 1.5v2.5a2 2 0 0 1-2 2A16 16 0 0 1 4.5 5.5a2 2 0 0 1 2-2Z" />
  </svg>
)
