<script setup lang="ts">
import { Link } from '@inertiajs/vue3';
import { computed } from 'vue';

import DurationBadge from '@/components/DurationBadge.vue';
import MetricTable, { type MetricColumn } from '@/components/MetricTable.vue';
import SqlBlock from '@/components/SqlBlock.vue';
import { count, duration, type SpanGroup } from '@/types/performance';

const props = defineProps<{
    groups: SpanGroup[];
    label: string;
    /** Sortable columns, as the server sorts them; without, the order is the server's. */
    sort?: string;
    sortable?: boolean;
    showRoutes?: boolean;
    showOp?: boolean;
    href?: (g: SpanGroup) => string | undefined;
}>();

const columns = computed<MetricColumn[]>(() => [
    { label: props.label },
    { label: 'Calls', sort: props.sortable ? 'calls' : undefined, numeric: true },
    { label: 'Average', sort: props.sortable ? 'avg' : undefined, numeric: true },
    { label: 'p95', numeric: true },
    { label: 'Total time', sort: props.sortable ? 'total_time' : undefined, numeric: true },
    ...(props.showRoutes ? [{ label: 'Routes', numeric: true }] : []),
]);
</script>

<template>
    <MetricTable :columns="columns" :sort="sort" default-sort="total_time">
        <tr v-for="g in groups" :key="g.group_hash" class="align-top">
            <td class="w-1/2 max-w-0 min-w-80 px-4 py-2.5">
                <span v-if="showOp" class="mb-1 block text-xs text-muted-foreground">{{ g.op }}</span>
                <Link v-if="href?.(g)" :href="href(g)!" class="block hover:underline"
                    ><SqlBlock :text="g.description" clamp
                /></Link>
                <SqlBlock v-else :text="g.description" clamp />
            </td>
            <td class="px-4 py-2.5 text-right tabular-nums">{{ count(g.count) }}</td>
            <td class="px-4 py-2.5 text-right tabular-nums">{{ duration(g.avg) }}</td>
            <td class="px-4 py-2.5 text-right"><DurationBadge :ms="g.p95" :slow="50" :very-slow="500" /></td>
            <td class="px-4 py-2.5 text-right tabular-nums">{{ duration(g.total_time) }}</td>
            <td v-if="showRoutes" class="px-4 py-2.5 text-right tabular-nums">{{ g.routes }}</td>
        </tr>
    </MetricTable>
</template>
