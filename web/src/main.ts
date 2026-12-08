import '@fontsource-variable/inter'
import '@fontsource-variable/jetbrains-mono'
import './style.css'
import { initializeColorMode } from './lib/theme'
import { createApp } from 'vue'
import { createPinia } from 'pinia'
import { PiniaColada } from '@pinia/colada'
import ui from '@nuxt/ui/vue-plugin'
import App from './App.vue'
import { router } from './router'

initializeColorMode()

const app = createApp(App)
app.use(createPinia())
app.use(PiniaColada)
app.use(router)
app.use(ui)
app.mount('#app')
