<template><Icon :name="resolved" size="sm" aria-hidden="true"/></template>
<script setup lang="ts">
import {computed} from 'vue'
import Icon from '@/components/icons/Icon.vue'
const props=defineProps<{name?:string;size?:string}>()
const resolved=computed(()=>{const n=props.name||'';if(n.includes('refresh'))return 'refresh';if(n.includes('check'))return 'check';if(n.includes('plus'))return 'plus';if(n.includes('key'))return 'key';if(n.includes('user'))return 'users';if(n.includes('copy'))return 'copy';if(n.includes('trash'))return 'trash';if(n.includes('arrow')||n.includes('chevron'))return 'chevronRight';return 'shieldKey'})
</script>
