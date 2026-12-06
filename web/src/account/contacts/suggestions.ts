import { useQuery } from '../../shared/query/index.ts'
import { uniqueSuggestions, type AddressSuggestion } from '../../shared/ui/index.ts'
import { usePeopleSuggestions } from '../usePeopleSuggestions.ts'
import { contactsKey, loadContacts } from './api.ts'

// Who a message may go to: the person's contacts first, then the people of the organisation. Suggestions are a
// help: while they load or if they can't be loaded, addresses can still be typed.
export function useRecipientSuggestions(): AddressSuggestion[] {
  const people = usePeopleSuggestions()
  const contacts = useQuery({ queryKey: contactsKey, queryFn: loadContacts })
  const own = (contacts.data?.contacts ?? []).flatMap((c) =>
    c.emails.map((e) => ({ address: e.value, hint: c.name || c.org, name: c.name || c.org })),
  )
  return uniqueSuggestions([...own, ...people])
}
