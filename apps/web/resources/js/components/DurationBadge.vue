<script setup lang="ts">
import { computed } from 'vue';

import Badge from '@/components/Badge.vue';
import { duration } from '@/types/performance';

// Thresholds in milliseconds: under the first green, under the second amber, then red.
const props = withDefaults(defineProps<{ ms: number | null; slow?: number; verySlow?: number }>(), {
    slow: 100,
    verySlow: 1000,
});

const tone = computed(() => {
    if (props.ms == null) return 'gray';
    if (props.ms < props.slow) return 'green';
    return props.ms < props.verySlow ? 'amber' : 'red';
});
</script>

<template>
    <Badge :tone="tone" class="tabular-nums">{{ duration(ms) }}</Badge>
</template>
