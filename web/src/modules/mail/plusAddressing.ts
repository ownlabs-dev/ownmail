import type { MailDomain } from './types.ts'

// takesTaggedAddresses: mail to name+tag@ reaches name@ unless the server says otherwise (older servers don't send it).
export const takesTaggedAddresses = (mail: Pick<MailDomain, 'plus_addressing'>) => mail.plus_addressing !== false
