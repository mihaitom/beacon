<template>
  <v-form class="own-setup" @submit.prevent="submit">
    <p class="text-body-medium text-medium-emphasis own-setup__note">
      {{ mode === 'first' ? $t('auth.setup.firstNote') : $t('auth.setup.resetNote') }}
    </p>

    <v-text-field
      v-model="code"
      :label="$t('auth.setup.code')"
      :readonly="mode === 'first' && folders !== null"
      variant="solo-filled"
      hide-details
      class="own-setup__field"
      id="setup-code"
      name="setup-code"
      autocapitalize="off"
      autocorrect="off"
      spellcheck="false"
      autocomplete="one-time-code"
    />

    <template v-if="mode === 'reset' || folders !== null">
      <v-text-field
        v-model="username"
        :label="mode === 'first' ? $t('auth.setup.adminName') : $t('auth.username')"
        variant="solo-filled"
        hide-details
        class="own-setup__field"
        id="setup-username"
        name="username"
        autocapitalize="off"
        autocorrect="off"
        spellcheck="false"
        autocomplete="username"
      />
      <v-text-field
        v-model="password"
        :label="mode === 'first' ? $t('auth.password') : $t('auth.setup.newPassword')"
        :type="showPassword ? 'text' : 'password'"
        :append-inner-icon="showPassword ? 'mdi-eye-off' : 'mdi-eye'"
        variant="solo-filled"
        hide-details
        class="own-setup__field"
        id="setup-password"
        name="password"
        autocomplete="new-password"
        @click:append-inner="showPassword = !showPassword"
      />
      <v-text-field
        v-model="repeat"
        :label="$t('settings.ownLibrary.repeatPassword')"
        :type="showPassword ? 'text' : 'password'"
        variant="solo-filled"
        hide-details
        class="own-setup__field"
        id="setup-password-repeat"
        name="password-repeat"
        autocomplete="new-password"
      />

      <template v-if="mode === 'first'">
        <div class="eyebrow-label own-setup__section">{{ $t('auth.setup.library') }}</div>
        <v-text-field
          v-if="folder !== EACH_MOUNTED"
          v-model="libraryName"
          :label="$t('auth.setup.libraryName')"
          variant="solo-filled"
          hide-details
          class="own-setup__field"
          id="setup-library-name"
          name="library-name"
          autocomplete="off"
        />
        <!-- The whole collection mounted at /music: its folders are artists,
           - not libraries. -->
        <v-select
          v-if="!rootMounted"
          v-model="folder"
          :items="folderItems"
          :label="$t('auth.setup.folder')"
          variant="solo-filled"
          hide-details
          class="own-setup__field"
        />
      </template>
    </template>

    <v-alert v-if="error" type="error" variant="tonal" density="compact" class="own-setup__error">
      {{ error }}
    </v-alert>

    <v-btn type="submit" color="primary" block :disabled="!canSubmit" :loading="busy">
      {{ submitLabel }}
    </v-btn>
    <v-btn
      v-if="mode === 'reset'"
      variant="text"
      block
      class="own-setup__cancel"
      @click="$emit('cancel')"
    >
      {{ $t('common.cancel') }}
    </v-btn>
  </v-form>
</template>

<script lang="ts">
import { defineComponent, type PropType } from 'vue'
import {
  getSetupFolders,
  ownLibraryErrorKey,
  resetOwnLibraryAdmin,
  setUpOwnLibrary,
  signInName,
  type OwnLibrarySignIn,
} from '@/services/connect/ownLibrary'

/** The folder choice that makes a library of every mounted folder. */
const EACH_MOUNTED = '\u0000each'

/** The first start of Beacon's own library, and the way back for an
 * administrator who lost the password: both with the code the library
 * writes to the container's log (docs/plans/own-library.md, "The first
 * account"). Emits the sign-in the library answers with. */
export default defineComponent({
  name: 'OwnLibrarySetup',
  props: {
    mode: { type: String as PropType<'first' | 'reset'>, required: true },
  },
  emits: {
    done: (signIn: OwnLibrarySignIn) => !!signIn.password,
    cancel: () => true,
  },
  data() {
    return {
      EACH_MOUNTED,
      code: '',
      username: '',
      password: '',
      repeat: '',
      showPassword: false,
      libraryName: 'Music',
      folder: '',
      // Null until the code has been checked, which is when they come.
      folders: null as string[] | null,
      mounted: [] as string[],
      rootMounted: false,
      busy: false,
      error: '',
    }
  },
  computed: {
    /** Two folders mounted on their own (a collection and an import, say)
     * are most likely meant as two libraries. */
    offersEachMounted(): boolean {
      return this.mounted.length > 1 && !this.rootMounted
    },
    folderItems(): { title: string; value: string }[] {
      const each = this.offersEachMounted
        ? [
            {
              title: this.$t('auth.setup.eachMounted', { folders: this.mounted.join(', ') }),
              value: EACH_MOUNTED,
            },
          ]
        : []
      return [
        ...each,
        ...(this.folders ?? []).map((f) => ({
          title: f === '' ? this.$t('auth.setup.allMusic') : f,
          value: f,
        })),
      ]
    },
    checkingCode(): boolean {
      return this.mode === 'first' && this.folders === null
    },
    canSubmit(): boolean {
      if (!this.code.trim()) return false
      if (this.checkingCode) return true
      return !!this.username.trim() && !!this.password && this.password === this.repeat
    },
    submitLabel(): string {
      if (this.checkingCode) return this.$t('auth.setup.continue')
      return this.mode === 'first' ? this.$t('auth.setup.create') : this.$t('auth.setup.reset')
    },
  },
  methods: {
    async submit() {
      if (!this.canSubmit || this.busy) return
      this.error = ''
      this.busy = true
      try {
        const name = signInName(navigator.userAgent, navigator.maxTouchPoints > 1)
        if (this.checkingCode) {
          const offered = await getSetupFolders(this.code)
          this.mounted = offered.mounted ?? []
          this.rootMounted = offered.rootMounted ?? false
          this.folders = offered.folders
          if (this.offersEachMounted) this.folder = EACH_MOUNTED
        } else if (this.mode === 'first') {
          this.$emit(
            'done',
            await setUpOwnLibrary({
              code: this.code,
              username: this.username.trim(),
              password: this.password,
              libraryName: this.libraryName.trim(),
              ...(this.folder === EACH_MOUNTED
                ? { folder: '', libraries: this.mounted }
                : { folder: this.rootMounted ? '' : this.folder }),
              name,
            }),
          )
        } else {
          this.$emit(
            'done',
            await resetOwnLibraryAdmin({
              code: this.code,
              username: this.username.trim(),
              password: this.password,
              name,
            }),
          )
        }
      } catch (error) {
        this.error = this.messageFor(ownLibraryErrorKey(error))
      } finally {
        this.busy = false
      }
    },
    messageFor(key: string | null): string {
      switch (key) {
        case 'wrong_code':
          return this.$t('auth.setup.wrongCode')
        case 'rate_limited':
          return this.$t('auth.setup.tooManyTries')
        case 'set_up':
          return this.$t('auth.setup.alreadySetUp')
        case 'bad_folder':
          return this.$t('auth.setup.badFolder')
        case 'no_such_admin':
          return this.$t('auth.setup.noSuchAdmin')
        case 'bad_request':
          return this.$t('settings.ownLibrary.usernameInvalid')
        default:
          return this.$t('settings.ownLibrary.failed')
      }
    },
  },
})
</script>

<style scoped>
.own-setup__note {
  margin-bottom: 16px;
}

/* The login form's gap between fields. */
.own-setup__field {
  margin-bottom: 12px;
}

.own-setup__section {
  margin: 12px 0 8px;
}

.own-setup__error {
  margin-bottom: 16px;
}

.own-setup__cancel {
  margin-top: 8px;
}
</style>
