import { describe, expect, it } from 'vitest'
import { accessToSend, emptyAccessFields } from '../loginAccess'

describe('accessToSend', () => {
  it.each(['none', 'basic', 'cloudflare', 'headers'] as const)(
    'sends nothing for %s without input',
    (kind) => {
      expect(accessToSend(kind, emptyAccessFields())).toBeUndefined()
      expect(accessToSend(kind, { ...emptyAccessFields(), username: null })).toBeUndefined()
    },
  )

  it('puts a Cloudflare token into its two headers', () => {
    const fields = { ...emptyAccessFields(), clientId: ' id ', clientSecret: 'secret' }
    expect(accessToSend('cloudflare', fields)).toEqual({
      kind: 'headers',
      headers: { 'CF-Access-Client-Id': 'id', 'CF-Access-Client-Secret': 'secret' },
    })
  })

  it('reads headers line by line, colons in a value included', () => {
    const fields = { ...emptyAccessFields(), headers: 'X-One: a:b\n\n  X-Two:c  \nbroken' }
    expect(accessToSend('headers', fields)).toEqual({
      kind: 'headers',
      headers: { 'X-One': 'a:b', 'X-Two': 'c', broken: '' },
    })
  })
})
