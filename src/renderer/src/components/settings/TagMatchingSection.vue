<template>
  <section class="settings-section">
    <div class="section-head">
      <h2 class="section-title">{{ $t('settings.tagMatchingTitle') }}</h2>
    </div>
    <div class="beacon-panel">
      <tag-preferences-setting />
      <acoust-id-setting />
    </div>
  </section>
</template>

<script lang="ts">
import AcoustIdSetting from './AcoustIdSetting.vue'
import TagPreferencesSetting from './TagPreferencesSetting.vue'

/** What matching tags with MusicBrainz goes by: the editions listed first,
 * and the key songs are recognised by their sound with. */
export default {
  name: 'TagMatchingSection',
  components: { AcoustIdSetting, TagPreferencesSetting },
}
</script>
