<template>
  <!-- Nothing with a library older than the setting, which would refuse it. -->
  <div v-if="failure || preferences" class="setting">
    <div class="tag-preferences__head">
      <h3 class="text-body-large">{{ $t('settings.tagPreferences.title') }}</h3>
      <setting-scopes :items="[{ scope: 'everyone' }]" />
    </div>
    <p v-if="failure" class="setting__hint">{{ failure }}</p>
    <template v-if="preferences">
      <p class="setting__description">{{ $t('settings.tagPreferences.hint') }}</p>
      <div class="tag-preferences__lists">
        <preference-list
          :model-value="preferences.countries"
          :label="$t('settings.tagPreferences.countries')"
          :choices="countries"
          ranked
          @update:model-value="change({ countries: $event })"
        />
        <preference-list
          :model-value="preferences.types"
          :label="$t('settings.tagPreferences.types')"
          :choices="types"
          :taken="preferences.avoidTypes"
          ranked
          @update:model-value="change({ types: $event })"
        />
        <preference-list
          :model-value="preferences.avoidTypes"
          :label="$t('settings.tagPreferences.avoidTypes')"
          :choices="types"
          :taken="preferences.types"
          @update:model-value="change({ avoidTypes: $event })"
        />
      </div>
    </template>
  </div>
</template>

<script lang="ts">
import {
  changeOwnLibrarySettings,
  getOwnLibrarySettings,
  type TagPreferences,
} from '@/services/connect/ownLibrary'
import { describeTagError } from '@/services/connect/tagging'
import { countryChoices } from '@/services/library/releaseCountries'
import { RELEASE_TYPES, releaseTypeName } from '@/services/library/releaseTypes'
import PreferenceList from './PreferenceList.vue'
import SettingScopes from './SettingScopes.vue'

/** Which editions a MusicBrainz match lists first, for the whole library.
 * ServicesSection shows it only to who edits tags. */
export default {
  name: 'TagPreferencesSetting',
  components: { PreferenceList, SettingScopes },
  data() {
    return {
      preferences: null as TagPreferences | null,
      /** What the library has: where a failed change goes back to. */
      kept: null as TagPreferences | null,
      saving: false,
      failure: '',
    }
  },
  computed: {
    types(): { value: string; title: string }[] {
      return RELEASE_TYPES.map((value) => ({
        value,
        title: releaseTypeName(value, this.$t, this.$te),
      }))
    },
    countries(): { value: string; title: string }[] {
      return countryChoices(this.$i18n.locale, this.$t)
    },
  },
  async created() {
    try {
      this.kept = this.preferences = (await getOwnLibrarySettings()).tagPreferences ?? null
    } catch (error) {
      this.failure = describeTagError(error, this.$t)
    }
  },
  methods: {
    /** Shown at once and saved behind it, one request at a time: several
     * steps up the list in a row must not overtake each other. */
    async change(change: Partial<TagPreferences>): Promise<void> {
      this.preferences = { ...this.preferences!, ...change }
      if (this.saving) return
      this.saving = true
      try {
        while (this.preferences !== this.kept) {
          const sent = this.preferences
          await changeOwnLibrarySettings({ tagPreferences: sent })
          this.kept = sent
        }
      } catch (error) {
        this.preferences = this.kept
        this.$emitter.emit('toast', {
          level: 'error',
          title: this.$t('settings.tagPreferences.title'),
          message: this.$t('settings.ownLibrary.failed'),
        })
        console.error('[settings] Changing the tagging preferences failed:', error)
      } finally {
        this.saving = false
      }
    },
  },
}
</script>

<style scoped>
.tag-preferences__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 8px;
}

.tag-preferences__lists {
  display: flex;
  flex-direction: column;
  gap: 18px;
}
</style>
