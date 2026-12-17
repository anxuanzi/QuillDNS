import '@fontsource-variable/inter'
import '@fontsource-variable/jetbrains-mono'
import './style.css'
import { initializeColorMode } from './lib/theme'
import { createApp } from 'vue'
import { createPinia } from 'pinia'
import { PiniaColada } from '@pinia/colada'
import ui from '@nuxt/ui/vue-plugin'
import App from './App.vue'
import LoginApp from './features/login/LoginApp.vue'
import { router } from './router'

initializeColorMode()

// The sign-in page is reached only by a full page load (the server or an
// expired session sends the browser there), so it stands alone: no shell,
// and none of the console's data requests, which would all be refused.
const signingIn = window.location.pathname === '/login'
const app = createApp(signingIn ? LoginApp : App)
app.use(createPinia())
app.use(PiniaColada)
if (!signingIn) app.use(router)
app.use(ui)
app.mount('#app')
