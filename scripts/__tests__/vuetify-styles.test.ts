import { mkdtempSync, rmSync, writeFileSync } from 'fs'
import { tmpdir } from 'os'
import { basename, join } from 'path'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { startingVuetifyStyles } from '../../vite.vuetify-deps'

describe('the Vuetify stylesheets of the app', () => {
  let root = ''
  beforeEach(() => {
    root = mkdtempSync(join(tmpdir(), 'beacon-styles-'))
  })
  afterEach(() => rmSync(root, { recursive: true }))

  function stylesFor(template: string, script = ''): string[] {
    writeFileSync(join(root, 'main.ts'), "import App from '@/App.vue'\n")
    writeFileSync(join(root, 'App.vue'), `<template>${template}</template>${script}`)
    return startingVuetifyStyles(root).map((file) => basename(file))
  }

  it('brings what a component is made of, and nothing of the others', () => {
    const styles = stylesFor('<v-text-field />')
    expect(styles).toEqual(expect.arrayContaining(['VTextField.css', 'VField.css', 'VInput.css']))
    expect(styles).not.toContain('VCard.css')
  })

  // `.v-field .v-chip` and `.v-chip.v-chip--size-small` are equally strong.
  it("keeps Vuetify's order, whichever component the app uses first", () => {
    const styles = stylesFor('<v-text-field /><v-chip />')
    expect(styles.indexOf('VChip.css')).toBeLessThan(styles.indexOf('VField.css'))
  })
  it('leaves what only a later page uses to that page', () => {
    writeFileSync(join(root, 'Later.vue'), '<template><v-date-picker /></template>')
    writeFileSync(join(root, 'Now.vue'), '<template><v-switch /></template>')
    const styles = stylesFor(
      '<v-chip />',
      "<script>\nimport Now from './Now.vue'\nconst later = () => import('./Later.vue')\n</script>",
    )
    expect(styles).toEqual(expect.arrayContaining(['VChip.css', 'VSwitch.css']))
    expect(styles).not.toContain('VDatePicker.css')
  })
})
