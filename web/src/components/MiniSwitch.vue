<script setup lang="ts">
// A compact on/off switch for table rows, where a full-size control per row
// would dominate the data.
defineProps<{ modelValue: boolean, label: string, busy?: boolean }>()
defineEmits<{ 'update:modelValue': [value: boolean] }>()
</script>

<template>
  <button
    type="button" role="switch" class="switch" :class="{ on: modelValue, busy }" :aria-checked="modelValue" :aria-label="label"
    :title="label" :disabled="busy" @click.stop="$emit('update:modelValue', !modelValue)"
  ><span class="knob" /></button>
</template>

<style scoped>
.switch {
  all: unset;
  position: relative;
  display: inline-block;
  width: 28px;
  height: 16px;
  border-radius: 99px;
  background: var(--qd-border-strong);
  cursor: pointer;
  vertical-align: middle;
  transition: background-color .18s var(--qd-ease), opacity .18s;
}
.switch.on { background: var(--qd-accent); }
.switch.busy { opacity: .5; cursor: progress; }
.switch:focus-visible { outline: 2px solid var(--qd-accent); outline-offset: 2px; }
.knob {
  position: absolute;
  top: 2px;
  left: 2px;
  width: 12px;
  height: 12px;
  border-radius: 99px;
  background: #fff;
  box-shadow: 0 1px 2px rgba(0, 0, 0, .25);
  transition: transform .18s var(--qd-ease);
}
.on .knob { transform: translateX(12px); }
</style>
