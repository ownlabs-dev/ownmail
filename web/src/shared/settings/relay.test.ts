import { describe, expect, it } from 'vitest'
import { keepsPassword, relayDraftErrors, relayInput, relayText } from './relay.ts'

const saved = { host: 'smtp.example.com', port: 465, username: 'me', password_set: true }

describe('relay form', () => {
  it('checks what was typed', () => {
    expect(relayDraftErrors({ host: '', port: '465', username: '', password: '' }, null).host).toBeTruthy()
    expect(relayDraftErrors({ host: 'smtp.example.com', port: '0', username: '', password: '' }, null).port).toBeTruthy()
    expect(relayDraftErrors({ host: 'smtp.example.com', port: 'abc', username: '', password: '' }, null).port).toBeTruthy()
    expect(relayDraftErrors({ host: 'smtp.example.com', port: '587', username: '', password: '' }, null)).toEqual({})
  })

  it('needs a password unless the saved one is for the same server and user', () => {
    const same = { host: 'SMTP.example.com', port: '587', username: 'me', password: '' }
    expect(keepsPassword(same, saved)).toBe(true)
    expect(relayDraftErrors(same, saved)).toEqual({})
    expect(relayDraftErrors({ ...same, host: 'other.example.com' }, saved).password).toBeTruthy()
    expect(relayDraftErrors({ ...same, username: 'you' }, saved).password).toBeTruthy()
    expect(relayDraftErrors({ ...same, host: 'other.example.com', password: 'pw' }, saved)).toEqual({})
  })

  it('sends the password only when typed', () => {
    expect(relayInput({ host: ' smtp.example.com ', port: '587', username: ' me ', password: '' })).toEqual({
      host: 'smtp.example.com',
      port: 587,
      username: 'me',
    })
    expect(relayInput({ host: 'smtp.example.com', port: '465', username: 'me', password: 'pw' }).password).toBe('pw')
  })

  it('describes the relay', () => {
    expect(relayText(null)).toBe('Directly to the receiving servers')
    expect(relayText(saved)).toBe('Through smtp.example.com:465 as me')
  })
})
