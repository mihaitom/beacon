<template>
  <section class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.appearanceTitle') }}</h2>
      <setting-scopes :items="scopeItems" />
    </div>
    <div class="beacon-panel">
      <div class="setting">
        <div class="scoped-row">
          <v-select
            :model-value="appearance.theme"
            class="scoped-row__control"
            :items="themeItems"
            :label="$t('settings.theme')"
            variant="solo-filled"
            hide-details
            @update:model-value="appearance.setTheme($event)"
          >
            <template #selection="{ item }">
              <span class="theme-option">
                <theme-swatch :colors="swatchOf(item.value!)" />
                {{ item.title }}
              </span>
            </template>
            <template #item="{ item, props: itemProps }">
              <v-list-item v-bind="itemProps" :subtitle="item.subtitle">
                <template #prepend>
                  <theme-swatch class="theme-option__swatch" :colors="swatchOf(item.value!)" />
                </template>
              </v-list-item>
            </template>
            <template #subheader="{ props: headerProps }">
              <v-list-subheader>{{ headerProps.title }}</v-list-subheader>
            </template>
          </v-select>
          <setting-scopes :items="scopeItems" part="theme" />
        </div>
        <v-btn
          variant="text"
          rounded="pill"
          prepend-icon="mdi-plus"
          :disabled="atThemeLimit"
          class="custom-themes__add"
          @click="addTheme"
        >
          {{ $t('settings.customThemeAdd') }}
        </v-btn>
      </div>

      <div class="setting">
        <div class="scoped-row">
          <v-switch
            :model-value="appearance.adaptiveAccent"
            class="scoped-row__control"
            color="primary"
            density="compact"
            hide-details
            :label="$t('settings.adaptiveAccent')"
            @update:model-value="appearance.setAdaptiveAccent(!!$event)"
          />
          <setting-scopes :items="scopeItems" part="accent" />
        </div>
        <p class="setting__hint">{{ $t('settings.adaptiveAccentHint') }}</p>
      </div>

      <!-- Only the two colours a theme is recognisable by: everything else
         - (the surfaces, the frame, whether text is light or dark) follows
         - from the background, the way the presets' own steps do. -->
      <div v-if="selected" class="setting">
        <div class="setting__label-row">
          <p class="setting__label setting__label--inline">{{ $t('settings.customTheme') }}</p>
          <setting-scopes :items="scopeItems" part="customThemes" />
        </div>
        <v-text-field
          :model-value="selected.name"
          :label="$t('settings.customThemeName')"
          variant="solo-filled"
          density="compact"
          maxlength="40"
          hide-details
          class="custom-themes__name"
          @update:model-value="appearance.renameCustomTheme($event)"
        />
        <div class="custom-colors">
          <v-menu
            v-for="field in colorFields"
            :key="field.key"
            :close-on-content-click="false"
            location="bottom start"
          >
            <template #activator="{ props: menuProps }">
              <v-btn v-bind="menuProps" variant="tonal" rounded="pill" class="custom-color">
                <span class="custom-color__chip" :style="{ background: selected[field.key] }" />
                <span class="custom-color__text">
                  <span>{{ field.label }}</span>
                  <span class="text-medium-emphasis">{{ selected[field.key] }}</span>
                </span>
              </v-btn>
            </template>
            <v-color-picker
              :model-value="selected[field.key]"
              mode="hex"
              :modes="['hex']"
              elevation="8"
              @update:model-value="setColor(field.key, $event)"
            />
          </v-menu>
        </div>
        <p v-if="lowContrast" class="setting__hint custom-colors__warning">
          {{ $t('settings.customThemeLowContrast') }}
        </p>
        <div class="custom-themes__actions">
          <v-btn variant="text" rounded="pill" @click="appearance.deleteCustomTheme(selected.id)">
            {{ $t('settings.customThemeDelete') }}
          </v-btn>
        </div>
      </div>
    </div>
  </section>
</template>

<script lang="ts">
import { useAppearanceStore } from '@/stores/appearance'
import {
  MAX_CUSTOM_THEMES,
  PRESET_THEMES,
  customTheme,
  type CustomTheme,
  type CustomThemeColors,
  type ThemeDefinitionColors,
  type ThemeId,
} from '@/plugins/theme'
import { contrast, isHexColor } from '@/services/themeColors'
import ThemeSwatch from '@/components/settings/ThemeSwatch.vue'
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'

/** A row of the theme menu: a theme, or Vuetify's subheader/divider. */
interface ThemeItem {
  type?: 'subheader' | 'divider'
  value?: ThemeId
  title?: string
  subtitle?: string
}

// Below this an accent no longer stands out as one: WCAG's floor for large
// text and for the parts of a control that have to be seen.
const MIN_ACCENT_CONTRAST = 3

/**
 * The app's theme: four presets and any number made from two colours.
 * Applied the moment it is picked (main.ts follows the store), for this
 * device only, while the self-made ones follow the account - see
 * stores/appearance.ts.
 */
export default {
  name: 'AppearanceSection',
  components: { SettingScopes, ThemeSwatch },
  computed: {
    scopeItems(): ScopeItem[] {
      return [
        { id: 'theme', scope: 'device' },
        { id: 'accent', scope: 'device' },
        { id: 'customThemes', shared: 'customThemes' },
      ]
    },
    appearance() {
      return useAppearanceStore()
    },
    selected(): CustomTheme | null {
      return this.appearance.selectedCustomTheme
    },
    atThemeLimit(): boolean {
      return this.appearance.customThemes.length >= MAX_CUSTOM_THEMES
    },
    themeItems(): ThemeItem[] {
      const preset = (id: ThemeId): ThemeItem => ({
        value: id,
        title: this.$t(`settings.themes.${id}.name`),
        subtitle: this.$t(`settings.themes.${id}.description`),
      })
      const own: ThemeItem[] = this.appearance.customThemes.map((theme) => ({
        value: theme.id,
        title: theme.name.trim() || this.$t('settings.customTheme'),
      }))
      return [
        { type: 'subheader', title: this.$t('settings.themeGroupDark') },
        preset('beacon'),
        preset('graphite'),
        { type: 'subheader', title: this.$t('settings.themeGroupLight') },
        preset('paper'),
        preset('glacier'),
        ...(own.length
          ? [
              { type: 'divider' as const },
              { type: 'subheader' as const, title: this.$t('settings.themeGroupCustom') },
              ...own,
            ]
          : []),
      ]
    },
    colorFields(): { key: keyof CustomThemeColors; label: string }[] {
      return [
        { key: 'background', label: this.$t('settings.customThemeBackground') },
        { key: 'primary', label: this.$t('settings.customThemeAccent') },
      ]
    },
    lowContrast(): boolean {
      if (!this.selected) return false
      const { background, primary } = this.selected
      return contrast(background, primary) < MIN_ACCENT_CONTRAST
    },
  },
  methods: {
    swatchOf(id: ThemeId): string[] {
      const own = this.appearance.customThemes.find((theme) => theme.id === id)
      const colors: ThemeDefinitionColors = own
        ? customTheme(own).colors!
        : PRESET_THEMES.find((preset) => preset.id === id)!.definition.colors!
      return [colors.background, colors.surface, colors.primary] as string[]
    },
    addTheme(): void {
      const n = this.appearance.customThemes.length + 1
      this.appearance.addCustomTheme(this.$t('settings.customThemeNewName', { n }))
    },
    setColor(key: keyof CustomThemeColors, value: string): void {
      // The picker can hand back an alpha channel (#RRGGBBAA) while it is
      // being typed into; a theme colour is opaque.
      const hex = typeof value === 'string' ? value.slice(0, 7) : ''
      if (isHexColor(hex)) this.appearance.setCustomColors({ [key]: hex })
    },
  },
}
</script>

<style scoped>
/* A control with the marks of where it holds at its end, for a setting
 * whose control is its own heading. */
.scoped-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.scoped-row__control {
  flex: 1 1 auto;
  min-width: 0;
}

.theme-option {
  display: inline-flex;
  align-items: center;
  gap: 10px;
}

.theme-option__swatch {
  margin-right: 14px;
}

.custom-themes__add {
  margin-top: 8px;
}

.custom-themes__name {
  margin-bottom: 12px;
}

.custom-themes__actions {
  margin-top: 12px;
}

.custom-colors {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
}

.custom-color.v-btn {
  height: auto;
  padding: 8px 14px 8px 8px;
  justify-content: flex-start;
}

.custom-color__chip {
  width: 32px;
  height: 32px;
  margin-right: 10px;
  border-radius: 8px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.2);
}

.custom-color__text {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 2px;
  font-variant-numeric: tabular-nums;
}

.custom-colors__warning {
  color: rgb(var(--v-theme-warning));
}
</style>
