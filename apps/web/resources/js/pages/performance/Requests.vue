<script setup lang="ts">
import { Head, Link } from '@inertiajs/vue3';
import { computed, defineAsyncComponent } from 'vue';

import Card from '@/components/Card.vue';
import DurationBadge from '@/components/DurationBadge.vue';
import MetricTable from '@/components/MetricTable.vue';
import ProjectNav from '@/components/ProjectNav.vue';
import StatTiles from '@/components/StatTiles.vue';
import { usePerformance } from '@/composables/usePerformance';
import {
    count,
    duration,
    percent,
    type PerformanceFilters,
    type Range,
    type RouteRow,
    type StatPoint,
    type Stats,
    type Tabs,
} from '@/types/performance';

// ECharts is large: it loads after the page.
const TimeSeriesChart = defineAsyncComponent(() => import('@/components/TimeSeriesChart.vue'));

const props = defineProps<{
    project: { name: string; slug: string; platform: string };
    filters: PerformanceFilters;
    range: Range;
    tabs: Tabs;
    environments: string[];
    overview: Stats;
    series: StatPoint[];
    routes: RouteRow[];
}>();

const { link } = usePerformance(props);
const times = computed(() => props.series.map((p) => p.t));

const tiles = computed(() => [
    { label: 'Requests', value: count(props.overview.count) },
    {
        label: '5xx',
        value: percent(props.overview.errors / (props.overview.count || 1)),
        hint: `${count(props.overview.errors)} responses`,
    },
    { label: 'p50', value: duration(props.overview.p50) },
    { label: 'p95', value: duration(props.overview.p95) },
    { label: 'Average', value: duration(props.overview.avg) },
    { label: 'Total time', value: duration(props.overview.total_time) },
]);

const columns = [
    { label: 'Route' },
    { label: 'Requests', sort: 'requests', numeric: true },
    { label: '5xx', sort: 'errors', numeric: true },
    { label: 'p50', numeric: true },
    { label: 'p95', sort: 'p95', numeric: true },
    { label: 'p99', numeric: true },
    { label: 'Average', sort: 'avg', numeric: true },
    { label: 'Total time', sort: 'total_time', numeric: true },
];
</script>

<template>
    <Head :title="`Requests · ${project.name}`" />
    <ProjectNav
        :project="project"
        :tabs="tabs"
        active="requests"
        :environment="filters.environment"
        :period="filters.period"
        :environments="environments"
    />

    <Card v-if="!overview.count" title="No data in this period">
        <p class="text-sm text-gray-600 dark:text-gray-400">Try a longer period or another environment.</p>
    </Card>

    <template v-else>
        <StatTiles :items="tiles" />
        <div class="grid gap-4 lg:grid-cols-3">
            <Card title="Requests">
                <TimeSeriesChart
                    :times="times"
                    :step="range.step"
                    unit="count"
                    label="Requests over time"
                    :series="[{ name: 'Requests', values: series.map((p) => p.count), color: '#6366f1' }]"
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
            <Card title="Status codes">
                <TimeSeriesChart
                    :times="times"
                    :step="range.step"
                    unit="count"
                    label="Responses by status class over time"
                    :series="[
                        { name: '2xx', values: series.map((p) => p.status_2xx), color: '#22c55e', stack: 's' },
                        { name: '3xx', values: series.map((p) => p.status_3xx), color: '#3b82f6', stack: 's' },
                        { name: '4xx', values: series.map((p) => p.status_4xx), color: '#f59e0b', stack: 's' },
                        { name: '5xx', values: series.map((p) => p.status_5xx), color: '#ef4444', stack: 's' },
                    ]"
                />
            </Card>
        </div>

        <MetricTable :columns="columns" :sort="filters.sort" default-sort="total_time">
            <tr v-for="r in routes" :key="r.method + ' ' + r.name">
                <td class="max-w-0 min-w-64 px-4 py-2">
                    <Link
                        :href="link('/requests/route', { method: r.method, name: r.name })"
                        class="block truncate font-mono text-xs hover:underline"
                        :title="`${r.method} ${r.name}`"
                        ><span class="font-semibold">{{ r.method }}</span> {{ r.name }}</Link
                    >
                </td>
                <td class="px-4 py-2 text-right tabular-nums">{{ count(r.count) }}</td>
                <td
                    class="px-4 py-2 text-right tabular-nums"
                    :class="{ 'text-red-600 dark:text-red-400': r.error_rate > 0 }"
                >
                    {{ percent(r.error_rate) }}
                </td>
                <td class="px-4 py-2 text-right tabular-nums">{{ duration(r.p50) }}</td>
                <td class="px-4 py-2 text-right"><DurationBadge :ms="r.p95" :slow="300" :very-slow="1000" /></td>
                <td class="px-4 py-2 text-right tabular-nums">{{ duration(r.p99) }}</td>
                <td class="px-4 py-2 text-right tabular-nums">{{ duration(r.avg) }}</td>
                <td class="px-4 py-2 text-right tabular-nums">{{ duration(r.total_time) }}</td>
            </tr>
        </MetricTable>
    </template>
</template>
