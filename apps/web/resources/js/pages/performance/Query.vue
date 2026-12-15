<script setup lang="ts">
import { Head, Link } from '@inertiajs/vue3';
import { Copy } from '@lucide/vue';
import { computed, ref } from 'vue';

import BackLink from '@/components/BackLink.vue';
import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import ChartPanel from '@/components/ChartPanel.vue';
import EmptyState from '@/components/EmptyState.vue';
import DataTable from '@/components/DataTable.vue';
import DurationBadge from '@/components/DurationBadge.vue';
import ViewFilters from '@/components/ViewFilters.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import QueryTypeBadge from '@/components/QueryTypeBadge.vue';
import SqlText from '@/components/SqlText.vue';
import { usePerformance } from '@/composables/usePerformance';
import {
    count,
    duration,
    type GroupRoute,
    type PerformanceFilters,
    type Range,
    type RepeatRow,
    type SlowSpan,
    type SpanGroup,
    type StatPoint,
    type Stats,
} from '@/types/performance';

const props = defineProps<{
    project: { name: string; slug: string; platform: string };
    filters: PerformanceFilters;
    range: Range;
    environments: string[];
    group: SpanGroup;
    stats: Stats;
    series: StatPoint[];
    routes: GroupRoute[];
    repeats: RepeatRow[];
    slowest: SlowSpan[];
}>();

const { link, trace } = usePerformance(props);
const times = computed(() => props.series.map((p) => p.t));
const info = computed(() => [
    { label: 'Calls', value: count(props.stats.count) },
    { label: 'Total time', value: duration(props.stats.total_time) },
    { label: 'Average', value: duration(props.stats.avg) },
    { label: 'p50', value: duration(props.stats.p50) },
    { label: 'p95', value: duration(props.stats.p95) },
    { label: 'p99', value: duration(props.stats.p99) },
    { label: 'Transactions', value: String(props.routes.length) },
    { label: 'Connection', value: props.group.connection ?? '—' },
    { label: 'Environment', value: props.filters.environment || 'All' },
]);

const copied = ref(false);
async function copySql() {
    await navigator.clipboard.writeText(props.group.description);
    copied.value = true;
    setTimeout(() => (copied.value = false), 2000);
}
</script>

<template>
    <Head :title="`Query · ${project.name}`" />
    <ViewFilters :environment="filters.environment" :period="filters.period" :environments="environments" />
    <div class="flex flex-col gap-3">
        <BackLink :href="link('/queries')" label="All queries" />
        <h1 class="min-w-0 font-semibold [&_code]:text-base" :title="group.description">
            <SqlText :text="group.description" />
        </h1>
        <div class="flex flex-wrap items-center gap-2 text-xs">
            <QueryTypeBadge :sql="group.description" />
            <span v-if="group.connection" class="rounded border px-2 py-0.5 font-mono text-muted-foreground">{{
                group.connection
            }}</span>
            <span class="font-mono text-muted-foreground">{{ group.op }}</span>
        </div>
    </div>

    <EmptyState
        v-if="!stats.count"
        title="Not run in this period"
        description="This query didn't run in the period and environment you picked."
    />

    <template v-else>
        <div class="grid gap-4 xl:grid-cols-2">
            <ChartPanel
                label="Calls"
                :value="count(stats.count)"
                :legend="[]"
                :times="times"
                :step="range.step"
                unit="count"
                height="h-48"
                :series="[{ name: 'Calls', values: series.map((p) => p.count), color: 'var(--data-info)' }]"
            />
            <ChartPanel
                label="Duration"
                :value="`${duration(stats.avg)} avg`"
                :legend="[
                    { label: 'p50', value: duration(stats.p50), color: 'var(--data-muted)' },
                    { label: 'p95', value: duration(stats.p95), color: 'var(--data-p95)' },
                ]"
                :times="times"
                :step="range.step"
                unit="ms"
                height="h-48"
                :series="[
                    { name: 'p50', values: series.map((p) => p.p50), color: 'var(--data-muted)', type: 'line' },
                    {
                        name: 'p95',
                        values: series.map((p) => p.p95),
                        color: 'var(--data-p95)',
                        type: 'line',
                        area: true,
                    },
                ]"
            />
        </div>

        <div class="grid items-start gap-4 xl:grid-cols-2">
            <Card title="Info">
                <dl class="grid grid-cols-2 gap-x-6 gap-y-2.5 font-mono text-sm sm:grid-cols-3">
                    <div v-for="item in info" :key="item.label">
                        <dt class="text-[11px] tracking-wider text-muted-foreground uppercase">{{ item.label }}</dt>
                        <dd class="mt-0.5 tabular-nums">{{ item.value }}</dd>
                    </div>
                </dl>
            </Card>
            <Card title="SQL">
                <template #actions>
                    <Button variant="secondary" size="sm" @click="copySql"
                        ><Copy class="size-3.5" /> {{ copied ? 'Copied' : 'Copy' }}</Button
                    >
                </template>
                <SqlText :text="group.description" format />
            </Card>
        </div>

        <section class="flex flex-col gap-2">
            <h2 class="text-base font-semibold">Run by</h2>
            <DataTable :columns="['Transaction', 'Calls', 'Average', 'p95', 'Total time']">
                <tr v-for="r in routes" :key="r.segment_op + r.segment_name">
                    <td class="max-w-0 min-w-64 px-4 py-2">
                        <span class="block truncate font-mono text-xs" :title="r.segment_name">{{
                            r.segment_name || '(unknown)'
                        }}</span>
                        <span class="text-xs text-muted-foreground">{{ r.segment_op }}</span>
                    </td>
                    <td class="px-4 py-2 tabular-nums">{{ count(r.count) }}</td>
                    <td class="px-4 py-2 tabular-nums">{{ duration(r.avg) }}</td>
                    <td class="px-4 py-2"><DurationBadge :ms="r.p95" :slow="50" :very-slow="500" /></td>
                    <td class="px-4 py-2 tabular-nums">{{ duration(r.total_time) }}</td>
                </tr>
            </DataTable>
        </section>

        <section v-if="repeats.length" class="flex flex-col gap-2">
            <h2 class="text-base font-semibold">N+1</h2>
            <DataTable :columns="['Transaction', 'Occurrences', 'Repeats (avg / max)', 'Last seen', 'Example']">
                <tr v-for="r in repeats" :key="r.segment_name">
                    <td class="max-w-0 min-w-64 px-4 py-2 font-mono text-xs">
                        <span class="block truncate">{{ r.segment_name }}</span>
                    </td>
                    <td class="px-4 py-2 tabular-nums">{{ count(r.occurrences) }}</td>
                    <td class="px-4 py-2 tabular-nums">{{ r.avg_repeats.toFixed(1) }} / {{ r.max_repeats }}</td>
                    <td class="px-4 py-2 text-xs whitespace-nowrap"><RelativeTime :at="r.last_seen" /></td>
                    <td class="px-4 py-2">
                        <Link :href="trace(r.trace_id, r.trace_ts)" class="font-mono text-xs hover:underline">{{
                            r.trace_id.slice(0, 8)
                        }}</Link>
                    </td>
                </tr>
            </DataTable>
        </section>

        <section class="flex flex-col gap-2">
            <h2 class="text-base font-semibold">Slowest runs</h2>
            <p class="text-xs text-muted-foreground">From the raw spans, kept 7 days.</p>
            <DataTable :columns="['When', 'Duration', 'Transaction', 'Environment', 'Trace']">
                <tr v-for="s in slowest" :key="s.trace_id + s.ts">
                    <td class="px-4 py-2 text-xs whitespace-nowrap"><RelativeTime :at="s.ts" /></td>
                    <td class="px-4 py-2"><DurationBadge :ms="s.duration_ms" :slow="50" :very-slow="500" /></td>
                    <td class="max-w-0 min-w-48 px-4 py-2 font-mono text-xs">
                        <span class="block truncate">{{ s.segment_name }}</span>
                    </td>
                    <td class="px-4 py-2">{{ s.environment || '(none)' }}</td>
                    <td class="px-4 py-2">
                        <Link :href="trace(s.trace_id, s.ts)" class="font-mono text-xs hover:underline">{{
                            s.trace_id.slice(0, 8)
                        }}</Link>
                    </td>
                </tr>
            </DataTable>
        </section>
    </template>
</template>
