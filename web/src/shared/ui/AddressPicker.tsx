import {
  Combobox,
  ComboboxChip,
  ComboboxChipRemove,
  ComboboxChips,
  ComboboxContent,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
  ComboboxValue,
  createComboboxController,
} from '@ui-sdk/react/combobox'
import { Field, FieldDescription, FieldError, FieldLabel } from '@ui-sdk/react/field'
import { useState, type KeyboardEvent, type ReactNode } from 'react'
import { addAddresses, limitMessage, matchSuggestions, SEPARATOR_KEYS, type AddressSuggestion } from './addressPicker.ts'
import { t } from '../i18n/index.ts'

const SHOWN_SUGGESTIONS = 50

type Props = {
  label: string
  name: string
  value: string[]
  onChange: (value: string[]) => void
  // Called with the text not yet turned into an address, so a form can refuse to save while some is left.
  onTextChange?: (text: string) => void
  suggestions?: readonly AddressSuggestion[]
  // Addresses never suggested, like the mailbox or forwarding being edited.
  exclude?: readonly string[]
  max: number
  placeholder?: string
  description?: ReactNode
  // An error from the form, shown when the field has none of its own.
  error?: string | null
  disabled?: boolean
  // Also takes domains, each standing for every address of it.
  domains?: boolean
}

// A field for e-mail addresses (and, with domains, whole domains): pick one of the suggestions while typing, or type any address and add it with
// Enter, a comma or by leaving the field. Each address shows as a chip; Backspace in the empty field removes
// the last one. With max 1, a new address replaces the current one.
export function AddressPicker({
  label,
  name,
  value,
  onChange,
  onTextChange,
  suggestions = [],
  exclude = [],
  max,
  placeholder,
  description,
  error,
  disabled,
  domains = false,
}: Props) {
  const [controller] = useState(() => createComboboxController<string, true>())
  const [query, setQuery] = useState('')
  const [ownError, setOwnError] = useState<string | null>(null)
  const shown = matchSuggestions(suggestions, query, [...exclude, ...value]).slice(0, SHOWN_SUGGESTIONS)
  const message = ownError ?? error ?? null

  function changeQuery(next: string) {
    setQuery(next)
    onTextChange?.(next)
  }

  // Turns the typed text into addresses; what can't be added stays in the field with a message.
  function commit(): boolean {
    if (!query.trim()) return false
    const result = addAddresses(max === 1 ? [] : value, query, max, domains)
    if (result.value.join() !== value.join()) onChange(result.value)
    setOwnError(result.error)
    changeQuery(result.rest)
    return true
  }

  function keyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (SEPARATOR_KEYS.has(event.key)) {
      event.preventDefault()
      commit()
    } else if (event.key === 'Enter' && controller.getHighlighted() === null && query.trim()) {
      // Nothing suggested is highlighted: Enter adds the typed text instead of sending the form.
      event.preventDefault()
      commit()
    }
  }

  function pickedChange(next: string[]) {
    setOwnError(null)
    if (max === 1 && next.length > 1) next = next.slice(-1)
    if (next.length > max) {
      setOwnError(limitMessage(max))
      return
    }
    onChange(next)
  }

  return (
    <Field name={name} invalid={message ? true : undefined} disabled={disabled}>
      <FieldLabel>{label}</FieldLabel>
      <Combobox
        multiple
        controller={controller}
        value={value}
        onValueChange={(next) => pickedChange(next as string[])}
        query={query}
        onQueryChange={(next, details) => {
          // Closing the list must not throw away what was typed; leaving the field adds it (onBlur).
          if (details.reason === 'focus-out' || details.reason === 'outside-press') return
          setOwnError(null)
          changeQuery(next)
        }}
        filter={false}
        autoHighlight
        disabled={disabled}
        itemToLabel={(address) => address}
        announcement={(change) =>
          change.type === 'removed'
            ? t({ defaultMessage: '{address} removed', description: 'Announced when an address was removed from a list' }, { address: change.label })
            : change.loading
              ? null
              : change.count === 0
                ? null
                : t({ defaultMessage: '{count, plural, one {# suggestion} other {# suggestions}}' }, { count: change.count })
        }
      >
        <ComboboxChips className="address-picker">
          <ComboboxValue>
            {(state) =>
              (state.value as string[]).map((address) => (
                <ComboboxChip key={address} value={address}>
                  {address}
                  <ComboboxChipRemove aria-label={t({ defaultMessage: 'Remove {address}' }, { address })}>
                    <svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true">
                      <path d="M4 4l8 8M12 4l-8 8" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" />
                    </svg>
                  </ComboboxChipRemove>
                </ComboboxChip>
              ))
            }
          </ComboboxValue>
          <ComboboxInput
            placeholder={value.length === 0 ? placeholder : undefined}
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            inputMode="email"
            onKeyDown={keyDown}
            onBlur={() => commit()}
          />
        </ComboboxChips>
        {shown.length > 0 ? (
          <ComboboxContent>
            <ComboboxList>
              {shown.map((entry) => (
                <ComboboxItem key={entry.address} value={entry.address} label={entry.address}>
                  <span className="address-picker-option">
                    <span className="address-picker-address">{entry.address}</span>
                    {entry.hint ? <span className="address-picker-hint">{entry.hint}</span> : null}
                  </span>
                </ComboboxItem>
              ))}
            </ComboboxList>
          </ComboboxContent>
        ) : null}
      </Combobox>
      {description ? <FieldDescription>{description}</FieldDescription> : null}
      {message ? <FieldError match>{message}</FieldError> : null}
    </Field>
  )
}
