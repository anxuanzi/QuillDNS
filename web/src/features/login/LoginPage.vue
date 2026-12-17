<script setup lang="ts">
import { nextTick, onMounted, ref } from 'vue'
import { ApiError, api, errorMessage, safeNext } from '../../lib/api'
import { useColorMode } from '../../lib/theme'
import { formatVersion } from '../../lib/format'

const { mode, toggle: toggleTheme } = useColorMode()
const password = ref('')
const reveal = ref(false)
const busy = ref(false)
const error = ref('')
const version = ref('')
const input = ref<{ inputRef?: HTMLInputElement } | null>(null)

onMounted(() => {
  document.title = 'Sign in · QuillDNS'
  api.health().then(health => { version.value = formatVersion(health.version) }).catch(() => {})
})

async function submit() {
  if (busy.value || !password.value) return
  busy.value = true
  error.value = ''
  try {
    await api.login(password.value)
    // A full load, so the console starts fresh with the new session.
    window.location.replace(safeNext(new URLSearchParams(window.location.search).get('next')))
  } catch (cause) {
    error.value = cause instanceof ApiError && cause.status === 401 ? 'That password is not correct.' : errorMessage(cause)
    busy.value = false
    password.value = ''
    // The field is re-enabled on the next render; focus it after that.
    await nextTick()
    input.value?.inputRef?.focus()
  }
}
</script>

<template>
  <div class="login">
    <UTooltip :text="mode === 'light' ? 'Switch to dark theme' : 'Switch to light theme'">
      <UButton
        class="theme" :icon="mode === 'light' ? 'i-lucide-moon' : 'i-lucide-sun'" color="neutral" variant="ghost"
        :aria-label="mode === 'light' ? 'Switch to dark theme' : 'Switch to light theme'" @click="toggleTheme"
      />
    </UTooltip>
    <main class="qd-card panel">
      <div class="brand">
        <img src="/brand/quilldns-mark.svg" alt="" width="32" height="32">
        <span class="brand-name">QuillDNS</span>
      </div>
      <h1>Sign in to the console</h1>
      <p class="muted lead">Enter the console password to continue.</p>
      <form novalidate @submit.prevent="submit">
        <UFormField label="Password" :error="error || undefined">
          <UInput
            ref="input" v-model="password" @update:model-value="error = ''" :type="reveal ? 'text' : 'password'" name="password" autocomplete="current-password"
            autofocus required class="w-full" size="lg" :disabled="busy" :ui="{ trailing: 'pe-1' }"
          >
            <template #trailing>
              <UButton
                color="neutral" variant="link" size="sm" :icon="reveal ? 'i-lucide-eye-off' : 'i-lucide-eye'"
                :aria-label="reveal ? 'Hide password' : 'Show password'" :aria-pressed="reveal" @click="reveal = !reveal"
              />
            </template>
          </UInput>
        </UFormField>
        <UButton type="submit" block size="lg" :loading="busy" :disabled="!password" icon="i-lucide-log-in">
          {{ busy ? 'Signing in…' : 'Sign in' }}
        </UButton>
      </form>
    </main>
    <p class="foot dim">{{ version }}</p>
  </div>
</template>

<style scoped>
.login {
  min-height: 100vh;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 16px;
  /* Anchored from the top rather than centred, so an error line appearing
     under the field does not shift the whole card. */
  padding: max(64px, 18vh) 16px 24px;
}
.theme { position: fixed; top: 12px; right: 12px; }
.panel { width: 100%; max-width: 380px; padding: 28px; box-shadow: var(--qd-shadow-pop); }
.brand { display: flex; align-items: center; gap: 10px; margin-bottom: 22px; }
.brand img { border-radius: 8px; }
.brand-name { font-size: 17px; font-weight: 700; letter-spacing: -.02em; color: var(--qd-text); }
h1 { margin: 0; font-size: 18px; font-weight: 650; letter-spacing: -.015em; color: var(--qd-text); }
.lead { margin: 4px 0 20px; font-size: 13px; }
form { display: flex; flex-direction: column; gap: 16px; }
.foot { margin: 0; min-height: 1.45em; font-size: 12px; }
@media (max-width: 480px) {
  .panel { padding: 22px 18px; }
}
</style>
