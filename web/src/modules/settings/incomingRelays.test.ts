import { describe, expect, it } from 'vitest'
import { incomingRelayErrors, incomingRelayInput, incomingRelaysText, networkProblem, type IncomingRelayDraft } from './incomingRelays.ts'

const draft = (over: Partial<IncomingRelayDraft> = {}): IncomingRelayDraft => ({
  name: 'Provider',
  networks: '203.0.113.25\n2001:db8::/48',
  mxHosts: '',
  backup: false,
  ...over,
})

describe('incoming relays form', () => {
  it('takes addresses and networks up to a sensible width', () => {
    for (const ok of ['203.0.113.25', '203.0.113.0/24', '10.1.0.0/16', '2001:db8::1', '2001:db8::/32']) expect(networkProblem(ok)).toBeNull()
    for (const bad of ['0.0.0.0/0', '10.0.0.0/15', '2001:db8::/31', '::/0', '203.0.113.300', 'relay.example', '203.0.113.0/33', '1.2.3.4/24/1']) {
      expect(networkProblem(bad)).toBeTruthy()
    }
  })

  it('checks what was typed', () => {
    expect(incomingRelayErrors(draft(), [])).toEqual({})
    expect(incomingRelayErrors(draft({ name: ' ' }), []).name).toBeTruthy()
    expect(incomingRelayErrors(draft(), [draft({ name: 'provider' })]).name).toBeTruthy()
    expect(incomingRelayErrors(draft({ networks: '' }), []).networks).toBeTruthy()
    expect(incomingRelayErrors(draft({ networks: '0.0.0.0/0' }), []).networks).toContain('too wide')
    expect(incomingRelayErrors(draft({ mxHosts: 'not a name' }), []).mxHosts).toBeTruthy()
  })

  it('sends clean lists; a backup needs server names', () => {
    expect(incomingRelayInput(draft({ name: ' Provider ', networks: '203.0.113.25, 203.0.113.26\n', mxHosts: 'MX1.Relay.example.\nmx1.relay.example', backup: true }))).toEqual({
      name: 'Provider',
      networks: ['203.0.113.25', '203.0.113.26'],
      mx_hosts: ['mx1.relay.example'],
      backup: true,
    })
    expect(incomingRelayInput(draft({ backup: true })).backup).toBe(false)
  })

  it('says where mail comes from', () => {
    expect(incomingRelaysText([])).toBe('Directly from the sending servers')
    expect(incomingRelaysText([{ name: 'A', networks: [], mx_hosts: [], backup: false }, { name: 'B', networks: [], mx_hosts: [], backup: true }])).toBe('Through A and B')
  })
})
