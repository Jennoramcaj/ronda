<script setup lang="ts">
import { Head, Link } from '@inertiajs/vue3';
import { computed } from 'vue';

import EmptyState from '@/components/EmptyState.vue';
import DurationBadge from '@/components/DurationBadge.vue';
import MetricTable from '@/components/MetricTable.vue';
import PageHeader from '@/components/PageHeader.vue';
import ViewFilters from '@/components/ViewFilters.vue';
import RequestCharts from '@/components/RequestCharts.vue';
import RouteName from '@/components/RouteName.vue';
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
} from '@/types/performance';

const props = defineProps<{
    project: { name: string; slug: string; platform: string };
    filters: PerformanceFilters;
    range: Range;
    environments: string[];
    overview: Stats;
    series: StatPoint[];
    routes: RouteRow[];
}>();

const { link } = usePerformance(props);

const tiles = computed(() => [
    { label: 'Requests', value: count(props.overview.count) },
    {
        label: 'Server errors (5xx)',
        value: percent(props.overview.errors / (props.overview.count || 1)),
        hint: `${count(props.overview.errors)} responses`,
        tone: props.overview.errors > 0 ? ('error' as const) : undefined,
    },
    { label: 'Median', value: duration(props.overview.p50) },
    { label: '95th percentile', value: duration(props.overview.p95) },
    { label: 'Average', value: duration(props.overview.avg) },
    { label: 'Time spent', value: duration(props.overview.total_time) },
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
    <PageHeader title="Requests" description="Every request to your app, by route.">
        <ViewFilters :environment="filters.environment" :period="filters.period" :environments="environments" />
    </PageHeader>

    <EmptyState
        v-if="!overview.count"
        title="No requests in this period"
        description="Try a longer period or another environment."
    />

    <template v-else>
        <StatTiles :items="tiles" />
        <RequestCharts :series="series" :step="range.step" />

        <h2 class="mt-2 text-base font-semibold">Routes</h2>
        <MetricTable :columns="columns" :sort="filters.sort" default-sort="total_time">
            <tr v-for="r in routes" :key="r.method + ' ' + r.name">
                <td class="w-2/5 max-w-0 min-w-72 px-4 py-2.5">
                    <Link
                        :href="link('/requests/route', { method: r.method, name: r.name })"
                        class="block hover:underline"
                    >
                        <RouteName :method="r.method" :name="r.name" />
                    </Link>
                </td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ count(r.count) }}</td>
                <td class="px-4 py-2.5 text-right tabular-nums" :class="{ 'text-data-error': r.error_rate > 0 }">
                    {{ percent(r.error_rate) }}
                </td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ duration(r.p50) }}</td>
                <td class="px-4 py-2.5 text-right"><DurationBadge :ms="r.p95" :slow="300" :very-slow="1000" /></td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ duration(r.p99) }}</td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ duration(r.avg) }}</td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ duration(r.total_time) }}</td>
            </tr>
        </MetricTable>
    </template>
</template>
