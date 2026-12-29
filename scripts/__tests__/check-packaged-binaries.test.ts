import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import afterPack, { findProblems, identify } from '../check-packaged-binaries.mjs'

const elf = (machine: number) => {
  const data = Buffer.alloc(64)
  data.write('\x7fELF', 'latin1')
  data.writeUInt16LE(machine, 18)
  return data
}
const pe = (machine: number) => {
  const data = Buffer.alloc(0x100)
  data.write('MZ')
  data.writeUInt32LE(0x80, 0x3c)
  data.write('PE\0\0', 0x80)
  data.writeUInt16LE(machine, 0x84)
  return data
}
const macho = (cpu: number) => {
  const data = Buffer.alloc(32)
  data.writeUInt32LE(0xfeedfacf, 0)
  data.writeUInt32LE(cpu, 4)
  return data
}
const fat = (magic: number, entrySize: number, cpus: number[]) => {
  const data = Buffer.alloc(8 + entrySize * cpus.length)
  data.writeUInt32BE(magic, 0)
  data.writeUInt32BE(cpus.length, 4)
  cpus.forEach((cpu, index) => data.writeUInt32BE(cpu, 8 + index * entrySize))
  return data
}

const ELF_X64 = elf(0x3e)
const ELF_ARM64 = elf(0xb7)
const PE_X64 = pe(0x8664)
const PE_ARM64 = pe(0xaa64)
const MAC_X64 = macho(0x01000007)
const MAC_ARM64 = macho(0x0100000c)
const MAC_BOTH = fat(0xcafebabe, 20, [0x01000007, 0x0100000c])
const MAC_BOTH_64 = fat(0xcafebabf, 32, [0x01000007, 0x0100000c])

let dir: string
beforeEach(() => {
  dir = fs.mkdtempSync(path.join(os.tmpdir(), 'packaged-'))
})
afterEach(() => fs.rmSync(dir, { recursive: true }))

const put = (file: string, data: Buffer) => {
  fs.mkdirSync(path.dirname(path.join(dir, file)), { recursive: true })
  fs.writeFileSync(path.join(dir, file), data)
}
const putBoth = (data: Buffer, extension = '') => {
  put(`connect-server/connect-server${extension}`, data)
  put(`ffmpeg/ffmpeg${extension}`, data)
}

describe('the binaries in a package', () => {
  it.each([
    ['linux', 'x64', ELF_X64, ''],
    ['linux', 'arm64', ELF_ARM64, ''],
    ['win32', 'x64', PE_X64, '.exe'],
    ['darwin', 'arm64', MAC_ARM64, ''],
    ['darwin', 'arm64', MAC_BOTH, ''],
    ['darwin', 'universal', MAC_BOTH, ''],
    ['darwin', 'universal', MAC_BOTH_64, ''],
  ])('may ship for %s %s', (platform, arch, data, extension) => {
    putBoth(data, extension)
    expect(findProblems(dir, platform, arch)).toEqual([])
  })

  it.each([
    ['linux', 'x64', ELF_ARM64, ''],
    ['win32', 'x64', PE_ARM64, '.exe'],
    ['win32', 'x64', ELF_X64, '.exe'],
    ['darwin', 'arm64', ELF_ARM64, ''],
    ['darwin', 'arm64', MAC_X64, ''],
    ['darwin', 'universal', MAC_ARM64, ''],
    ['linux', 'x64', Buffer.from('#!/bin/sh\n'), ''],
    ['linux', 'x64', Buffer.alloc(0), ''],
  ])('are refused for %s %s when made for another', (platform, arch, data, extension) => {
    putBoth(data, extension)
    const problems = findProblems(dir, platform, arch)
    expect(problems.some((problem) => problem.startsWith('connect-server/'))).toBe(true)
    expect(problems.some((problem) => problem.startsWith('ffmpeg/'))).toBe(true)
  })

  it('are refused for Windows when they lie there under their Linux names', () => {
    putBoth(ELF_X64)
    expect(findProblems(dir, 'win32', 'x64')).toEqual(
      expect.arrayContaining([
        'connect-server/connect-server.exe is missing',
        'ffmpeg/ffmpeg.exe is missing',
      ]),
    )
  })

  it('need the backend, while ffmpeg may be left out', () => {
    expect(findProblems(dir, 'linux', 'x64')).toEqual(['connect-server/connect-server is missing'])
  })

  it('are read from a real executable too', () => {
    const format = { linux: 'ELF', darwin: 'Mach-O', win32: 'PE' }[process.platform as string]
    const found = identify(process.execPath)
    expect(found?.format).toBe(format)
    expect(found?.archs).toContain(process.arch)
  })

  it('stop the build when they do not fit', () => {
    putBoth(ELF_X64)
    // electron-builder's own numbers: 1 is x64, 3 arm64.
    const context = (arch: number) => ({
      appOutDir: dir,
      electronPlatformName: 'linux',
      arch,
      packager: { getResourcesDir: (out: string) => out },
    })
    expect(() => afterPack(context(1))).not.toThrow()
    expect(() => afterPack(context(3))).toThrow(/ELF x64, needed is ELF arm64/)
  })
})
