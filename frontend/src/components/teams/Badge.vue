<template><span class="inline-flex rounded-full bg-gray-100 px-2 py-1 text-xs dark:bg-dark-700" :data-color="color"><slot>{{ label }}</slot></span></template><script setup lang="ts">
defineProps<{label?:string;color?:string;variant?:string;size?:string;icon?:string;ui?:unknown}>();
</script>