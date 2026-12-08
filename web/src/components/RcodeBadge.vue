<script setup lang="ts">
import { computed } from 'vue'

// DNS response codes. Success is quiet so that the exceptions stand out:
// NXDOMAIN is a warning (often a typo or a search-domain probe), everything
// else is a failure.
const props = defineProps<{ rcode: string }>()
const tone = computed(() => props.rcode === 'NOERROR' ? 'ok' : props.rcode === 'NXDOMAIN' ? 'warn' : 'bad')
const icon = computed(() => tone.value === 'warn' ? 'i-lucide-circle-help' : 'i-lucide-triangle-alert')
</script>

<template>
  <span v-if="tone === 'ok'" class="ok">{{ rcode }}</span>
  <span v-else class="qd-chip" :class="tone"><UIcon :name="icon" class="icon" />{{ rcode }}</span>
</template>

<style scoped>
.ok { font-size: 12px; color: var(--qd-dim); }
.icon { width: 11px; height: 11px; }
</style>
