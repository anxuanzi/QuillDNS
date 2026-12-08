<script setup lang="ts">
import { confirmState, settleConfirm } from '../lib/confirm'
</script>

<template>
  <UModal
    :open="confirmState.open" :title="confirmState.options.title"
    :description="confirmState.options.description" :ui="{ content: 'max-w-md', footer: 'justify-end' }"
    @update:open="(value: boolean) => { if (!value) settleConfirm(false) }"
  >
    <template #footer>
      <UButton color="neutral" variant="ghost" @click="settleConfirm(false)">Cancel</UButton>
      <UButton :color="confirmState.options.danger ? 'error' : 'primary'" autofocus @click="settleConfirm(true)">
        {{ confirmState.options.confirmLabel ?? 'Confirm' }}
      </UButton>
    </template>
  </UModal>
</template>
