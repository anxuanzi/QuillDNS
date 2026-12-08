import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import ui from '@nuxt/ui/vite'

export default defineConfig({
  plugins: [
    vue(),
    ui({
      // QuillDNS owns its light-first preference. Disable Nuxt UI's second color-mode
      // controller so it cannot overwrite the saved class after app initialization.
      colorMode: false,
      // The console must work on networks with no internet access, and must never
      // tell a third party which pages an operator opens: every icon is compiled
      // into the bundle instead of being fetched from the Iconify API at runtime.
      icon: { clientBundle: { scan: true } },
      ui: { colors: { primary: 'quill', neutral: 'slate' } }
    })
  ],
  build: { outDir: '../webassets/dist', emptyOutDir: true },
  server: { proxy: { '/api': 'http://127.0.0.1:8080' } }
})
