<template><span class="inline-flex h-8 w-8 items-center justify-center rounded-full bg-primary-100 text-primary-800">{{ (alt||'U').slice(0,1) }}</span></template><script setup lang="ts">
defineProps<{alt?:string;src?:string;size?:string;icon?:string;ui?:unknown}>();
</script>