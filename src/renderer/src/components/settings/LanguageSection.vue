<template>
  <section class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.language') }}</h2>
      <setting-scopes :items="scopeItems" />
    </div>
    <div class="beacon-panel">
      <div class="setting">
        <v-select
          v-model="locale"
          :items="localeOptions"
          :label="$t('settings.language')"
          variant="solo-filled"
          hide-details
          @update:model-value="onLocaleChange"
        />
      </div>
    </div>
  </section>
</template>

<script lang="ts">
import { getLocale, type SupportedLocale } from '@/i18n'
import { setLocale } from '@/services/localeSetting'
import SettingScopes, { type ScopeItem } from './SettingScopes.vue'

/** Each language under its own name, so it can be found whatever the
 * app is set to now. */
const LOCALE_OPTIONS = [
  { title: 'Deutsch', value: 'de' },
  { title: 'English', value: 'en' },
  { title: 'Español', value: 'es' },
  { title: 'Français', value: 'fr' },
  { title: 'Italiano', value: 'it' },
]

export default {
  name: 'LanguageSection',
  components: { SettingScopes },
  data() {
    return {
      locale: getLocale(),
    }
  },
  computed: {
    scopeItems(): ScopeItem[] {
      return [{ shared: 'locale' }]
    },
    localeOptions() {
      return LOCALE_OPTIONS
    },
  },
  methods: {
    onLocaleChange(value: SupportedLocale) {
      setLocale(value)
    },
  },
}
</script>
