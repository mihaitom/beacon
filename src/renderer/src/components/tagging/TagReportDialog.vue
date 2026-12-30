<template>
  <v-dialog v-model="open" max-width="720" scrollable>
    <v-card class="beacon-dialog">
      <v-card-title>{{ $t('tagging.report.title') }}</v-card-title>
      <v-card-text>
        <p class="text-body-medium tag-report__theirs">{{ $t('tagging.report.theirs') }}</p>
        <p class="text-body-medium text-medium-emphasis">{{ $t('tagging.report.intro') }}</p>
        <p class="text-body-medium tag-report__how">
          {{ $t('tagging.report.how') }}
          <a :href="FORM" target="_blank" rel="noopener">{{ $t('tagging.report.form') }}</a>
        </p>
        <div v-if="!text" class="tag-report__waiting" role="status">
          <v-progress-circular indeterminate color="primary" :aria-label="$t('common.loading')" />
        </div>
        <pre v-else class="tag-report__text">{{ text }}</pre>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn variant="text" @click="open = false">{{ $t('common.close') }}</v-btn>
        <v-btn variant="text" color="primary" :disabled="!text" @click="save">
          {{ $t('tagging.report.save') }}
        </v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script lang="ts">
import { saveBlob } from '@/services/download'
import { tagReport, type TagReportParts } from '@/services/library/tagReport'
import { GITHUB_URL } from '@/services/project'

/** What somebody attaches to a bug report about wrong tags, shown in full
 * before it is saved: it ends up in public. */
export default {
  name: 'TagReportDialog',
  data() {
    return {
      FORM: `${GITHUB_URL}/issues/new?template=bug_report.yml`,
      open: false,
      text: '',
      /** Which opening is the last. */
      asked: 0,
    }
  },
  methods: {
    async show(parts: TagReportParts): Promise<void> {
      const mine = ++this.asked
      this.text = ''
      this.open = true
      const text = await tagReport(parts)
      if (mine === this.asked) this.text = text
    },
    save(): void {
      const stamp = new Date().toISOString().slice(0, 16).replace(/[-:]/g, '').replace('T', '-')
      // Not .json: not everything an issue is written in takes that.
      saveBlob(new Blob([this.text], { type: 'text/plain' }), `beacon-tags-${stamp}.txt`)
    },
  },
}
</script>

<style scoped>
.tag-report__theirs {
  margin-bottom: 8px;
}

.tag-report__how {
  margin: 8px 0 16px;
}

.tag-report__waiting {
  display: flex;
  justify-content: center;
  padding: 24px;
}

.tag-report__text {
  padding: 12px 16px;
  border: 1px solid var(--beacon-hairline);
  border-radius: 8px;
  background: rgb(var(--v-theme-surface-bright));
  font-family: ui-monospace, 'SF Mono', Consolas, monospace;
  font-size: 0.8125rem;
  line-height: 1.6;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  user-select: text;
}
</style>
