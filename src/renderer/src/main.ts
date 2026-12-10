import './assets/main.css'

import { createApp } from 'vue'
import { createPinia } from 'pinia'
import 'vuetify/styles'
import '@mdi/font/css/materialdesignicons.css'
import { createVuetify } from 'vuetify'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { de, en, es, fr, it } from 'vuetify/locale'

import App from './App.vue'
import router from './router'
import { i18n } from './i18n'
import { emitter } from './emitter'
import { installDevHandle } from './devHandle'
import { themeOptions } from './plugins/theme'
import { initTheme, loadThemePreference, useAppearanceStore } from './stores/appearance'

const vuetify = createVuetify({
  components,
  directives,
  theme: themeOptions(loadThemePreference()),
  // Only for the components that are handed the app's language through a
  // v-locale-provider (the log's calendar): the default stays English.
  locale: { messages: { de, en, es, fr, it } },
})

document.documentElement.setAttribute('lang', i18n.global.locale as unknown as string)

const app = createApp(App)

const pinia = createPinia()
app.use(pinia)
initTheme(vuetify.theme, useAppearanceStore(pinia))
app.use(router)
app.use(vuetify)
app.use(i18n)
app.config.globalProperties.$emitter = emitter

if (import.meta.env.DEV) installDevHandle(app, pinia, router)

app.mount('#app')
