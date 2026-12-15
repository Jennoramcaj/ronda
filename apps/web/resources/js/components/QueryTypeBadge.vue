<script setup lang="ts">
import { computed } from 'vue';

import { queryType } from '@/lib/sql';

// What a query does, from its SQL: reads blue, writes amber, the rest grey.
const props = defineProps<{ sql: string }>();
const type = computed(() => queryType(props.sql));
const labels = { read: 'Read', write: 'Write', schema: 'Schema', transaction: 'Tx', other: 'Other' };
</script>

<template>
    <span
        class="inline-flex w-14 shrink-0 justify-center rounded px-1.5 py-0.5 font-mono text-[10px] font-semibold tracking-wider uppercase ring-1 ring-inset"
        :class="
            type === 'read'
                ? 'bg-data-info/10 text-data-info ring-data-info/30'
                : type === 'write'
                  ? 'bg-data-warn/10 text-data-warn ring-data-warn/30'
                  : 'bg-muted text-muted-foreground ring-border'
        "
        >{{ labels[type] }}</span
    >
</template>
