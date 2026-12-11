<template><button :type="type" class="btn" :class="color==='primary'?'btn-primary':'btn-secondary'" :disabled="disabled||loading" v-bind="$attrs"><Icon v-if="icon&&!loading" :name="icon"/><span v-if="loading" aria-hidden="true">…</span><slot>{{ label }}</slot></button></template>
<script setup lang="ts">
import Icon from './Icon.vue'
withDefaults(defineProps<{type?:'button'|'submit'|'reset';label?:string;color?:string;variant?:string;icon?:string;size?:string;square?:boolean;loading?:boolean;disabled?:boolean;ui?:unknown}>(),{type:'button'})
</script>