<script setup lang="ts">
defineProps<{ type: string }>()
</script>

<template>
  <span class="type mono">{{ type }}</span>
</template>

<style scoped>
.type {
  display: inline-block;
  min-width: 44px;
  padding: 2px 6px;
  border-radius: 5px;
  border: 1px solid var(--qd-border);
  background: var(--qd-sunken);
  color: var(--qd-text-2);
  font-size: 11px;
  font-weight: 600;
  line-height: 14px;
  text-align: center;
}
</style>
