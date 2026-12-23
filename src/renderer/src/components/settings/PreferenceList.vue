<template>
  <div class="preference-list">
    <p class="setting__label preference-list__label">{{ label }}</p>
    <component
      :is="ranked ? 'ol' : 'ul'"
      v-if="modelValue.length"
      :aria-label="label"
      class="preference-list__items"
    >
      <li v-for="(value, i) in modelValue" :key="value" class="preference-list__item">
        <span v-if="ranked" class="text-body-small text-medium-emphasis preference-list__rank">
          {{ $n(i + 1) }}
        </span>
        <span class="text-body-medium preference-list__name">{{ nameOf(value) }}</span>
        <template v-if="ranked">
          <v-btn
            :ref="(el: unknown) => keep(value, 'up', el)"
            icon="mdi-arrow-up"
            variant="text"
            size="small"
            :disabled="i === 0"
            :aria-label="$t('settings.tagPreferences.up', { name: nameOf(value) })"
            @click="move(i, -1)"
          />
          <v-btn
            :ref="(el: unknown) => keep(value, 'down', el)"
            icon="mdi-arrow-down"
            variant="text"
            size="small"
            :disabled="i === modelValue.length - 1"
            :aria-label="$t('settings.tagPreferences.down', { name: nameOf(value) })"
            @click="move(i, 1)"
          />
        </template>
        <v-btn
          :ref="(el: unknown) => keep(value, 'remove', el)"
          icon="mdi-close"
          variant="text"
          size="small"
          :aria-label="$t('settings.tagPreferences.remove', { name: nameOf(value) })"
          @click="remove(i)"
        />
      </li>
    </component>
    <v-autocomplete
      ref="add"
      v-model="picked"
      v-model:search="search"
      :items="open"
      :label="$t('settings.tagPreferences.add')"
      :no-data-text="$t('settings.tagPreferences.none')"
      :aria-label="`${label}: ${$t('settings.tagPreferences.add')}`"
      variant="solo-filled"
      density="compact"
      auto-select-first
      hide-details
      @update:model-value="add"
    />
  </div>
</template>

<script lang="ts">
import { markRaw, type PropType } from 'vue'

type Action = 'up' | 'down' | 'remove'

/** The element of a Vuetify button's ref. */
type Button = { $el: HTMLButtonElement }

/** A list put together from given choices, in an order of its own when
 * ranked. It only says what the list is to be; keeping it is the owner's. */
export default {
  name: 'PreferenceList',
  props: {
    modelValue: { type: Array as PropType<string[]>, required: true },
    label: { type: String, required: true },
    choices: { type: Array as PropType<{ value: string; title: string }[]>, required: true },
    /** Values that cannot be chosen here, besides the ones in the list. */
    taken: { type: Array as PropType<string[]>, default: () => [] },
    ranked: { type: Boolean, default: false },
  },
  emits: ['update:modelValue'],
  data() {
    return {
      picked: null as string | null,
      search: '',
      // Not for the template: where the focus goes after a change.
      buttons: markRaw(new Map<string, Button>()),
    }
  },
  computed: {
    open(): { value: string; title: string }[] {
      const gone = new Set([...this.modelValue, ...this.taken])
      return this.choices.filter(({ value }) => !gone.has(value))
    },
    names(): Map<string, string> {
      return new Map(this.choices.map(({ value, title }) => [value, title]))
    },
  },
  methods: {
    nameOf(value: string): string {
      return this.names.get(value) ?? value
    },
    keep(value: string, action: Action, button: unknown): void {
      const key = `${action} ${value}`
      if (button) this.buttons.set(key, button as Button)
      else this.buttons.delete(key)
    },
    async add(value: string | null): Promise<void> {
      if (!value) return
      this.$emit('update:modelValue', [...this.modelValue, value])
      await this.$nextTick()
      this.picked = null
      this.search = ''
    },
    async move(from: number, by: -1 | 1): Promise<void> {
      const list = [...this.modelValue]
      const [value] = list.splice(from, 1)
      list.splice(from + by, 0, value!)
      this.$emit('update:modelValue', list)
      await this.$nextTick()
      // The row took its buttons along. At the end of the list the one
      // pressed is disabled, and only the other can hold the focus.
      const [same, other]: Action[] = by < 0 ? ['up', 'down'] : ['down', 'up']
      const pressed = this.buttons.get(`${same} ${value}`)?.$el
      const next = pressed?.disabled ? this.buttons.get(`${other} ${value}`)?.$el : pressed
      next?.focus()
    },
    async remove(at: number): Promise<void> {
      const list = this.modelValue.filter((_, i) => i !== at)
      this.$emit('update:modelValue', list)
      await this.$nextTick()
      const next = list[Math.min(at, list.length - 1)]
      if (next) this.buttons.get(`remove ${next}`)?.$el.focus()
      else (this.$refs.add as { focus: () => void } | undefined)?.focus()
    },
  },
}
</script>

<style scoped>
.preference-list__label {
  margin-bottom: 6px;
}

.preference-list__items {
  list-style: none;
  margin: 0 0 8px;
  padding: 0;
}

.preference-list__item {
  display: flex;
  align-items: center;
  min-height: 40px;
}

.preference-list__item + .preference-list__item {
  border-top: 1px solid var(--beacon-hairline);
}

.preference-list__rank {
  width: 24px;
  font-variant-numeric: tabular-nums;
}

.preference-list__name {
  flex: 1;
  min-width: 0;
}
</style>
