<script setup lang="ts">
import { Link } from '@inertiajs/vue3';
import { ArrowUpRight, Database } from '@lucide/vue';
import { computed } from 'vue';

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
    { label: 'Total', sort: props.sortable ? 'total_time' : undefined, numeric: true },
    { label: 'Avg', sort: props.sortable ? 'avg' : undefined, numeric: true },
    { label: 'p95', numeric: true },
    ...(props.showRoutes ? [{ label: 'Routes', numeric: true }] : []),
    ...(props.href ? [{ label: '' }] : []),
]);
</script>

<template>
    <MetricTable :columns="columns" :sort="sort" default-sort="total_time">
        <tr v-for="g in groups" :key="g.group_hash" class="align-top">
            <td class="w-full max-w-0 min-w-80 px-4 py-2.5">
                <span v-if="showOp" class="mb-1 block text-xs text-muted-foreground">{{ g.op }}</span>
                <div class="flex gap-2">
                    <Database v-if="label === 'Query'" class="mt-0.5 size-3.5 shrink-0 text-muted-foreground" />
                    <Link v-if="href?.(g)" :href="href(g)!" class="block min-w-0 flex-1 hover:underline"
                        ><SqlBlock :text="g.description" clamp
                    /></Link>
                    <SqlBlock v-else :text="g.description" clamp />
                </div>
            </td>
            <td class="px-4 py-2.5 text-right tabular-nums">{{ count(g.count) }}</td>
            <td class="px-4 py-2.5 text-right tabular-nums">{{ duration(g.total_time) }}</td>
            <td class="px-4 py-2.5 text-right tabular-nums">{{ duration(g.avg) }}</td>
            <td class="px-4 py-2.5 text-right tabular-nums">{{ duration(g.p95) }}</td>
            <td v-if="showRoutes" class="px-4 py-2.5 text-right tabular-nums">{{ g.routes }}</td>
            <td v-if="href" class="w-10 px-2 py-2">
                <Link
                    v-if="href(g)"
                    :href="href(g)!"
                    class="flex size-7 items-center justify-center rounded-md border text-muted-foreground hover:text-foreground"
                    :aria-label="`Open ${label.toLowerCase()}`"
                    ><ArrowUpRight class="size-3.5"
                /></Link>
            </td>
        </tr>
    </MetricTable>
</template>
