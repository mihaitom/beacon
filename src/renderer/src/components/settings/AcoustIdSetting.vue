<template>
  <!-- Nothing where Beacon has no application key of its own: no key of
     - the administrator's would help. -->
  <div v-if="failure || (link && link.state !== 'unavailable')" class="setting">
    <div class="acoustid-setting__head">
      <h3 class="text-body-large">AcoustID</h3>
      <setting-scopes :items="[{ scope: 'everyone' }]" />
    </div>
    <p v-if="failure" class="setting__hint">{{ failure }}</p>
    <tag-acoust-id v-else :link="link" @update:link="link = $event" />
  </div>
</template>

<script lang="ts">
import TagAcoustId from '@/components/tagging/TagAcoustId.vue'
import { describeTagError, getAcoustId, type AcoustIdLink } from '@/services/connect/tagging'
import SettingScopes from './SettingScopes.vue'

/** The installation's AcoustID key, for recognising songs by their sound
 * while matching tags. ServicesSection shows it only to who edits tags. */
export default {
  name: 'AcoustIdSetting',
  components: { SettingScopes, TagAcoustId },
  data() {
    return { link: null as AcoustIdLink | null, failure: '' }
  },
  async created() {
    try {
      this.link = await getAcoustId()
    } catch (error) {
      this.failure = describeTagError(error, this.$t)
    }
  },
}
</script>

<style scoped>
.acoustid-setting__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 8px;
}
</style>
