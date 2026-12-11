<template><input class="input w-full" :type="type" :value="modelValue ?? ''" :disabled="disabled" v-bind="$attrs" @input="update" /></template>
<script setup lang="ts">
const props=withDefaults(defineProps<{modelValue?:string|number|null;type?:string;disabled?:boolean;ui?:unknown;size?:string;icon?:string}>(),{type:'text'});const emit=defineEmits<{'update:modelValue':[string|number]}>();function update(e:Event){const value=(e.target as HTMLInputElement).value;emit('update:modelValue',props.type==='number'&&value!==''?Number(value):value)}
</script>