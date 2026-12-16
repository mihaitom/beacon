<template>
  <section class="settings-section">
    <h2 class="section-title">
      {{ $t('settings.language') }}
      <setting-scope shared="locale" inline />
    </h2>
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
import SettingScope from './SettingScope.vue'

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
  components: { SettingScope },
  data() {
    return {
      locale: getLocale(),
    }
  },
  computed: {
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
