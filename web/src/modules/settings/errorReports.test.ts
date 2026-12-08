import { describe, expect, it } from 'vitest'
import { shortFile, shortFunction } from './errorReports.ts'

describe('error report example', () => {
  it('shortens functions and files to their package', () => {
    expect(shortFunction('github.com/ownlabs-dev/ownmail/internal/mail/smtpd.(*session).store')).toBe('smtpd.(*session).store')
    expect(shortFunction('main.main')).toBe('main.main')
    expect(shortFile('github.com/ownlabs-dev/ownmail/internal/mail/smtpd/session.go', 727)).toBe('smtpd/session.go:727')
    expect(shortFile('main.go', 3)).toBe('main.go:3')
  })
})
