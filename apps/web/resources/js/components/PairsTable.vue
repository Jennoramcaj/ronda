<script setup lang="ts">
import type { Pair } from '@/types/issues';

defineProps<{ pairs: Pair[] }>();
</script>

<template>
    <dl class="grid grid-cols-[minmax(6rem,max-content)_1fr] gap-x-4 gap-y-1.5 text-[13px]">
        <template v-for="(pair, i) in pairs" :key="i">
            <dt class="font-mono break-all text-muted-foreground">{{ pair.key }}</dt>
            <dd class="font-mono break-all whitespace-pre-wrap">{{ pair.value }}</dd>
        </template>
    </dl>
</template>
