<template>
  <div v-if="status && offered" class="sound-check">
    <tool-progress
      :title="headline"
      :line="line"
      :failure="failure || broken"
      :percent="(status.checked / Math.max(1, status.songs)) * 100"
      :bar="status.running"
    >
      <v-btn
        v-if="status.running"
        variant="tonal"
        rounded="pill"
        prepend-icon="mdi-stop"
        :loading="sending"
        @click="act(() => check.stop())"
      >
        {{ $t('importing.stop') }}
      </v-btn>
      <v-btn
        v-else-if="open"
        :variant="first ? 'flat' : 'tonal'"
        :color="first ? 'primary' : undefined"
        rounded="pill"
        prepend-icon="mdi-waveform"
        :loading="sending"
        @click="start(false)"
      >
        {{ $t('tools.sound.check', { n: $n(open) }, open) }}
      </v-btn>
      <template v-else-if="detailed">
        <v-btn
          v-if="status.unreadable"
          variant="text"
          rounded="pill"
          :disabled="sending"
          @click="start(false)"
        >
          {{ $t('tools.sound.retryUnreadable') }}
        </v-btn>
        <v-btn variant="text" rounded="pill" :loading="sending" @click="startAgain">
          {{ $t('tools.sound.again') }}
        </v-btn>
      </template>
      <v-btn
        v-if="!detailed && (status.checked || status.other)"
        variant="tonal"
        rounded="pill"
        append-icon="mdi-arrow-right"
        :to="{ name: 'sound-check' }"
      >
        {{ $t('tools.sound.show') }}
      </v-btn>
    </tool-progress>
    <div v-if="linking" class="beacon-panel">
      <h3 class="eyebrow-label panel-title">AcoustID</h3>
      <tag-acoust-id :link="link" @update:link="onLink" />
    </div>
    <ask-dialog ref="ask" />
  </div>
</template>

<script lang="ts">
import AskDialog from '@/components/AskDialog.vue'
import TagAcoustId from '@/components/tagging/TagAcoustId.vue'
import type { SoundCheckStatus } from '@/services/connect/soundCheck'
import { describeTagError, getAcoustId, type AcoustIdLink } from '@/services/connect/tagging'
import { useSoundCheckStore } from '@/stores/soundCheck'
import ToolProgress from './ToolProgress.vue'

/** What AcoustID takes, measured: a little under its limit of three. */
const SONGS_A_SECOND = 2.8

/** Whether the tags of the whole library match the sound: how far that check
 * is, what came of it, and its button. In the overview of the tags, and with
 * `detailed` over the songs it found (SoundCheckView.vue). */
export default {
  name: 'SoundCheckPanel',
  components: { AskDialog, TagAcoustId, ToolProgress },
  props: {
    detailed: { type: Boolean, default: false },
    /** Whether something else on the page is to be done first. */
    waits: { type: Boolean, default: false },
  },
  emits: { offered: (offered: boolean) => typeof offered === 'boolean' },
  data() {
    return {
      link: null as AcoustIdLink | null,
      linkAsked: false,
      linking: false,
      /** What to do once AcoustID is connected. */
      again: false,
      sending: false,
      failure: '',
    }
  },
  computed: {
    check() {
      return useSoundCheckStore()
    },
    status(): SoundCheckStatus | null {
      return this.check.status
    },
    /** Not where Beacon has no key of its own at AcoustID, nor without music. */
    offered(): boolean {
      const { status } = this
      if (!status?.songs) return false
      return status.checked > 0 || (this.linkAsked && this.link?.state !== 'unavailable')
    },
    /** Whether it is the page's main action: until it has begun once. */
    first(): boolean {
      return !this.status?.checked && !this.waits
    },
    open(): number {
      return this.status ? Math.max(0, this.status.songs - this.status.checked) : 0
    },
    broken(): string {
      const failure = this.status?.failure
      return failure ? this.$t(`tools.sound.failure.${failure}`) : ''
    },
    headline(): string {
      const { running, checked, songs, other } = this.status!
      if (running)
        return this.$t('tools.sound.running', { done: this.$n(checked), n: this.$n(songs) }, songs)
      if (!checked && !other) return this.$t('tools.sound.title')
      return other
        ? this.$t('tools.sound.other', { n: this.$n(other) }, other)
        : this.$t('tools.sound.noneOther')
    },
    line(): string {
      const { running, waiting, keyNeeded, checked, songs, other, unknown, unreadable } =
        this.status!
      if (keyNeeded) return this.$t('tagging.refused.acoustid_key_needed')
      if (waiting) return this.$t('tools.sound.waiting')
      if (!running && !checked && !other)
        return [
          this.$t('tools.sound.intro'),
          this.detailed ? '' : this.$t('tools.sound.before'),
          this.$t('tools.sound.takes', { time: this.time(songs) }),
        ]
          .filter(Boolean)
          .join(' ')
      return [
        running
          ? this.$t('tools.sound.left', { time: this.time(this.open) })
          : this.$t('tools.sound.checked', { done: this.$n(checked), n: this.$n(songs) }, songs),
        running && other ? this.$t('tools.sound.other', { n: this.$n(other) }, other) : '',
        // In detail the bar below says these (SoundCheckSummary.vue).
        unknown && !this.detailed
          ? this.$t('tools.sound.unknown', { n: this.$n(unknown) }, unknown)
          : '',
        unreadable && !this.detailed
          ? this.$t('tools.sound.unreadable', { n: this.$n(unreadable) }, unreadable)
          : '',
      ]
        .filter(Boolean)
        .join(' · ')
    },
  },
  watch: {
    offered: {
      immediate: true,
      handler(offered: boolean) {
        this.$emit('offered', offered)
      },
    },
    /** Not asked for a library that cannot check. */
    status: {
      immediate: true,
      async handler(status: SoundCheckStatus | null, before?: SoundCheckStatus | null) {
        if (!status || before) return
        try {
          this.link = await getAcoustId()
        } catch (error) {
          console.warn('[tagging] AcoustID not asked:', error)
        }
        this.linkAsked = true
      },
    },
  },
  created() {
    this.check.watch()
  },
  beforeUnmount() {
    this.check.unwatch()
  },
  methods: {
    time(songs: number): string {
      const minutes = Math.ceil(songs / SONGS_A_SECOND / 60)
      const [value, unit] = minutes < 90 ? [minutes, 'minute'] : [Math.round(minutes / 60), 'hour']
      return new Intl.NumberFormat(this.$i18n.locale, {
        style: 'unit',
        unit: unit as string,
        unitDisplay: 'long',
      }).format(value as number)
    },
    async act(call: () => Promise<void>): Promise<void> {
      this.sending = true
      this.failure = ''
      try {
        await call()
      } catch (error) {
        this.failure = describeTagError(error, this.$t)
      } finally {
        this.sending = false
      }
    },
    async start(again: boolean): Promise<void> {
      this.again = again
      // Somebody may have connected it in the settings meanwhile, and a key
      // that worked may be gone.
      if (this.link?.state !== 'linked' || this.status?.keyNeeded) await this.askLink()
      if (this.linking) return
      await this.act(() => this.check.start(again))
      if (this.status?.keyNeeded) await this.askLink()
    },
    async askLink(): Promise<void> {
      this.link = await getAcoustId().catch(() => this.link)
      this.linking = !!this.link && this.link.state !== 'linked'
    },
    async startAgain(): Promise<void> {
      const songs = this.status?.songs ?? 0
      const agreed = await (this.$refs.ask as InstanceType<typeof AskDialog>).ask({
        title: `${this.$t('tools.sound.again')}?`,
        lines: [
          this.$t('tools.sound.againHint'),
          this.$t('tools.sound.takes', { time: this.time(songs) }),
        ],
        confirm: this.$t('importing.go'),
        cancel: this.$t('common.cancel'),
      })
      if (agreed) await this.start(true)
    },
    onLink(link: AcoustIdLink): void {
      this.link = link
      if (link.state !== 'linked') return
      this.linking = false
      void this.start(this.again)
    },
  },
}
</script>

<style scoped>
.sound-check {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
</style>
