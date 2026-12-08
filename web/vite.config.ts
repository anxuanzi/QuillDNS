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
        // They also show up to about twelve options before scrolling, so a
        // short list such as the record types is never cut mid-item.
        select: { slots: { content: 'min-w-fit max-h-[min(22rem,var(--reka-select-content-available-height,22rem))]' } },
        selectMenu: { slots: { content: 'min-w-fit max-h-[min(22rem,var(--reka-combobox-content-available-height,22rem))]' } }
      }
    })
  ],
  build: { outDir: '../webassets/dist', emptyOutDir: true },
  server: { proxy: { '/api': 'http://127.0.0.1:8080' } }
})
