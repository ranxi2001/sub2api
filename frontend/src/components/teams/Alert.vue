<template><div class="rounded-xl border p-4" :role="color==='error'?'alert':'status'"><p v-if="title" class="font-medium">{{ title }}</p><p v-if="description" class="mt-1 text-sm">{{ description }}</p><slot/><slot name="actions"/></div></template><script setup lang="ts">
defineProps<{title?:string;description?:string;color?:string;variant?:string;icon?:string;ui?:unknown}>();
</script>