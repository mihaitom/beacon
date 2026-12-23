import { describe, expect, it } from 'vitest'
import { ConnectApiError } from '../http'
import { patternProblem } from '../filePaths'

const refused = (body: unknown) =>
  Object.assign(new ConnectApiError('x', 400), { status: 400, body }) as ConnectApiError

describe('patternProblem', () => {
  it('says what is wrong and what it is about', () => {
    expect(patternProblem(refused({ detail: 'pattern', reason: 'unknown first name' }))).toEqual({
      key: 'unknown',
      about: 'first name',
    })
    expect(patternProblem(refused({ detail: 'pattern', reason: 'no_title' }))).toEqual({
      key: 'no_title',
      about: '',
    })
  })

  it('leaves other errors, and problems it has no words for, to the caller', () => {
    expect(patternProblem(refused({ detail: 'busy' }))).toBeNull()
    expect(patternProblem(refused({ detail: 'pattern', reason: 'new_kind x' }))).toBeNull()
    expect(patternProblem(new Error('offline'))).toBeNull()
  })
})
