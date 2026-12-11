<template><textarea class="input w-full" :value="modelValue" v-bind="$attrs" @input="emit('update:modelValue',($event.target as HTMLTextAreaElement).value)" /></template><script setup lang="ts">
defineProps<{modelValue?:string;ui?:unknown;autoresize?:boolean}>();const emit=defineEmits<{'update:modelValue':[string]}>();
</script>