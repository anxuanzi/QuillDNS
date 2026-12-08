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
      ui: {
        colors: { primary: 'quill', neutral: 'slate' },
        // A menu is as wide as its control by default, which truncates options
        // whenever the selected value is shorter than they are ("A" vs "CNAME").
        select: { slots: { content: 'min-w-fit' } },
        selectMenu: { slots: { content: 'min-w-fit' } }
      }
    })
  ],
  build: { outDir: '../webassets/dist', emptyOutDir: true },
  server: { proxy: { '/api': 'http://127.0.0.1:8080' } }
})
