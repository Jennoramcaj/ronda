<script setup lang="ts">
import { Head, Link } from '@inertiajs/vue3';
import { computed, defineAsyncComponent } from 'vue';

import Breadcrumbs from '@/components/Breadcrumbs.vue';
import Card from '@/components/Card.vue';
import DataTable from '@/components/DataTable.vue';
import DurationBadge from '@/components/DurationBadge.vue';
import ProjectNav from '@/components/ProjectNav.vue';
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
    type Tabs,
} from '@/types/performance';

const TimeSeriesChart = defineAsyncComponent(() => import('@/components/TimeSeriesChart.vue'));

const props = defineProps<{
    project: { name: string; slug: string; platform: string };
    filters: PerformanceFilters;
    range: Range;
    tabs: Tabs;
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
    { label: 'p50', value: duration(props.stats.p50) },
    { label: 'p95', value: duration(props.stats.p95) },
    { label: 'p99', value: duration(props.stats.p99) },
    { label: 'Total time', value: duration(props.stats.total_time) },
]);
</script>

<template>
    <Head :title="`Query · ${project.name}`" />
    <ProjectNav
        :project="project"
        :tabs="tabs"
        active="queries"
        :environment="filters.environment"
        :period="filters.period"
        :environments="environments"
    />
    <Breadcrumbs :items="[{ label: 'Queries', href: link('/queries') }, { label: short }]" />

    <Card>
        <span class="mb-2 block text-xs text-gray-500">{{ group.op }}</span>
        <SqlBlock :text="group.description" />
    </Card>

    <Card v-if="!stats.count" title="No data in this period">
        <p class="text-sm text-gray-600 dark:text-gray-400">This query didn't run in the period and environment.</p>
    </Card>

    <template v-else>
        <StatTiles :items="tiles" />
        <div class="grid gap-4 lg:grid-cols-2">
            <Card title="Calls">
                <TimeSeriesChart
                    :times="times"
                    :step="range.step"
                    unit="count"
                    label="Calls over time"
                    :series="[{ name: 'Calls', values: series.map((p) => p.count), color: '#6366f1' }]"
                />
            </Card>
            <Card title="Duration">
                <TimeSeriesChart
                    :times="times"
                    :step="range.step"
                    unit="ms"
                    label="p50 and p95 durations over time"
                    :series="[
                        { name: 'p50', values: series.map((p) => p.p50), color: '#6366f1', type: 'line' },
                        { name: 'p95', values: series.map((p) => p.p95), color: '#f59e0b', type: 'line' },
                    ]"
                />
            </Card>
        </div>

        <section class="flex flex-col gap-2">
            <h2 class="font-semibold">Run by</h2>
            <DataTable :columns="['Transaction', 'Calls', 'Average', 'p95', 'Total time']">
                <tr v-for="r in routes" :key="r.segment_op + r.segment_name">
                    <td class="max-w-0 min-w-64 px-4 py-2">
                        <span class="block truncate font-mono text-xs" :title="r.segment_name">{{
                            r.segment_name || '(unknown)'
                        }}</span>
                        <span class="text-xs text-gray-500">{{ r.segment_op }}</span>
                    </td>
                    <td class="px-4 py-2 tabular-nums">{{ count(r.count) }}</td>
                    <td class="px-4 py-2 tabular-nums">{{ duration(r.avg) }}</td>
                    <td class="px-4 py-2"><DurationBadge :ms="r.p95" :slow="50" :very-slow="500" /></td>
                    <td class="px-4 py-2 tabular-nums">{{ duration(r.total_time) }}</td>
                </tr>
            </DataTable>
        </section>

        <section v-if="repeats.length" class="flex flex-col gap-2">
            <h2 class="font-semibold">N+1</h2>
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
            <h2 class="font-semibold">Slowest runs</h2>
            <p class="text-xs text-gray-500">From the raw spans, kept 7 days.</p>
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
