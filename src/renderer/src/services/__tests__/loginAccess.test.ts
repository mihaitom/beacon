import { describe, expect, it } from 'vitest'
import { accessToSend, certificateToSend, emptyAccessFields } from '../loginAccess'

describe('accessToSend', () => {
  it.each(['none', 'basic', 'cloudflare', 'headers'] as const)(
    'sends nothing for %s without input',
    (kind) => {
      expect(accessToSend(kind, emptyAccessFields())).toBeUndefined()
      expect(accessToSend(kind, { ...emptyAccessFields(), username: null })).toBeUndefined()
    },
  )

  it('sends a certificate by itself or along with a login', async () => {
    const certificate = await certificateToSend([new File(['abc'], 'me.p12')], null)
    expect(certificate).toEqual({ files: [btoa('abc')], password: '' })
    expect(accessToSend('basic', emptyAccessFields(), certificate)).toEqual({
      kind: 'certificate',
      certificate,
    })
    const fields = { ...emptyAccessFields(), username: 'me', password: 'app' }
    expect(accessToSend('basic', fields, certificate)).toEqual({
      kind: 'basic',
      username: 'me',
      password: 'app',
      certificate,
    })
  })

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
