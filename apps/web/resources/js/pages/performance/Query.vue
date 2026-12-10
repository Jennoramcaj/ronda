<script setup lang="ts">
import { Head, Link } from '@inertiajs/vue3';
import { computed, defineAsyncComponent } from 'vue';

import BackLink from '@/components/BackLink.vue';
import Card from '@/components/Card.vue';
import EmptyState from '@/components/EmptyState.vue';
import DataTable from '@/components/DataTable.vue';
import DurationBadge from '@/components/DurationBadge.vue';
import PageHeader from '@/components/PageHeader.vue';
import ViewFilters from '@/components/ViewFilters.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import SqlBlock from '@/components/SqlBlock.vue';
import StatTiles from '@/components/StatTiles.vue';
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

const TimeSeriesChart = defineAsyncComponent(() => import('@/components/TimeSeriesChart.vue'));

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
const short = computed(() =>
    props.group.description.length > 60 ? props.group.description.slice(0, 60) + '…' : props.group.description,
);

const tiles = computed(() => [
    { label: 'Calls', value: count(props.stats.count) },
    { label: 'Average', value: duration(props.stats.avg) },
    { label: 'Median', value: duration(props.stats.p50) },
    { label: '95th percentile', value: duration(props.stats.p95) },
    { label: '99th percentile', value: duration(props.stats.p99) },
    { label: 'Time spent', value: duration(props.stats.total_time) },
]);
</script>

<template>
    <Head :title="`Query · ${project.name}`" />
    <PageHeader :title="short">
        <template #above><BackLink :href="link('/queries')" label="All queries" /></template>
        <ViewFilters :environment="filters.environment" :period="filters.period" :environments="environments" />
    </PageHeader>

    <Card>
        <span class="mb-2 block text-xs text-muted-foreground">{{ group.op }}</span>
        <SqlBlock :text="group.description" />
    </Card>

    <EmptyState
        v-if="!stats.count"
        title="Not run in this period"
        description="This query didn't run in the period and environment you picked."
    />

    <template v-else>
        <StatTiles :items="tiles" />
        <div class="grid gap-4 xl:grid-cols-2">
            <Card title="Calls" flush
                ><div class="px-3 pb-3">
                    <TimeSeriesChart
                        :times="times"
                        :step="range.step"
                        unit="count"
                        label="Calls over time"
                        :series="[{ name: 'Calls', values: series.map((p) => p.count), color: 'var(--data-info)' }]"
                    /></div
            ></Card>
            <Card title="Duration" description="Median and 95th percentile." flush
                ><div class="px-3 pb-3">
                    <TimeSeriesChart
                        :times="times"
                        :step="range.step"
                        unit="ms"
                        label="p50 and p95 durations over time"
                        :series="[
                            { name: 'p50', values: series.map((p) => p.p50), color: 'var(--data-info)', type: 'line' },
                            { name: 'p95', values: series.map((p) => p.p95), color: 'var(--data-p95)', type: 'line' },
                        ]"
                    /></div
            ></Card>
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
