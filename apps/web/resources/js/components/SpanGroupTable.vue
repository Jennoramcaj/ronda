<script setup lang="ts">
import { Link, usePage } from '@inertiajs/vue3';
import { ArrowUpRight, Database } from '@lucide/vue';
import { computed } from 'vue';

import MetricTable, { type MetricColumn } from '@/components/MetricTable.vue';
import QueryTypeBadge from '@/components/QueryTypeBadge.vue';
import SqlBlock from '@/components/SqlBlock.vue';
import SqlText from '@/components/SqlText.vue';
import { count, duration, type SpanGroup } from '@/types/performance';

const props = withDefaults(
    defineProps<{
        groups: SpanGroup[];
        label: string;
        /** Sortable columns, as the server sorts them; without, the order is the server's. */
        sort?: string;
        defaultSort?: string;
        sortable?: boolean;
        showRoutes?: boolean;
        showOp?: boolean;
        /** Queries: the type, the SQL coloured on one line, and the connection, which filters the list. */
        queries?: boolean;
        href?: (g: SpanGroup) => string | undefined;
    }>(),
    { defaultSort: 'total_time' },
);

const columns = computed<MetricColumn[]>(() => [
    { label: props.label },
    ...(props.queries ? [{ label: 'Connection' }] : []),
    { label: 'Calls', sort: props.sortable ? 'calls' : undefined, numeric: true },
    { label: 'Total', sort: props.sortable ? 'total_time' : undefined, numeric: true },
    { label: 'Avg', sort: props.sortable ? 'avg' : undefined, numeric: true },
    { label: 'p95', numeric: true },
    ...(props.showRoutes ? [{ label: 'Routes', numeric: true }] : []),
    ...(props.href ? [{ label: '' }] : []),
]);

const page = usePage();
function connectionHref(connection: string): string {
    const url = new URL(page.url, 'http://localhost');
    url.searchParams.set('connection', connection);
    return url.pathname + url.search;
}
</script>

<template>
    <MetricTable :columns="columns" :sort="sort" :default-sort="defaultSort">
        <tr v-for="g in groups" :key="g.group_hash" :class="queries ? 'align-middle' : 'align-top'">
            <td v-if="queries" class="w-full max-w-0 min-w-80 px-4 py-2.5">
                <div class="flex min-w-0 items-center gap-2.5">
                    <QueryTypeBadge :sql="g.description" />
                    <Link
                        v-if="href?.(g)"
                        :href="href(g)!"
                        class="min-w-0 flex-1 hover:opacity-80"
                        :title="g.description"
                        ><SqlText :text="g.description"
                    /></Link>
                    <SqlText v-else :text="g.description" class="min-w-0 flex-1" />
                </div>
            </td>
            <td v-else class="w-full max-w-0 min-w-80 px-4 py-2.5">
                <span v-if="showOp" class="mb-1 block text-xs text-muted-foreground">{{ g.op }}</span>
                <div class="flex gap-2">
                    <Database v-if="label === 'Query'" class="mt-0.5 size-3.5 shrink-0 text-muted-foreground" />
                    <Link v-if="href?.(g)" :href="href(g)!" class="block min-w-0 flex-1 hover:underline"
                        ><SqlBlock :text="g.description" clamp
                    /></Link>
                    <SqlBlock v-else :text="g.description" clamp />
                </div>
            </td>
            <td v-if="queries" class="px-4 py-2.5 text-xs whitespace-nowrap">
                <Link
                    v-if="g.connection"
                    :href="connectionHref(g.connection)"
                    preserve-scroll
                    class="font-mono text-muted-foreground hover:text-foreground hover:underline"
                    :title="`Only the queries of ${g.connection}`"
                    >{{ g.connection }}</Link
                >
                <span v-else class="text-muted-foreground">—</span>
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
