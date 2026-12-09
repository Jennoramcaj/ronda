<script setup lang="ts">
import { Head, Link } from '@inertiajs/vue3';
import { computed, defineAsyncComponent } from 'vue';

import Badge from '@/components/Badge.vue';
import Breadcrumbs from '@/components/Breadcrumbs.vue';
import Card from '@/components/Card.vue';
import DataTable from '@/components/DataTable.vue';
import DurationBadge from '@/components/DurationBadge.vue';
import ProjectNav from '@/components/ProjectNav.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import SpanGroupTable from '@/components/SpanGroupTable.vue';
import StatTiles from '@/components/StatTiles.vue';
import { usePerformance } from '@/composables/usePerformance';
import { levelTones } from '@/types/issues';
import {
    count,
    duration,
    percent,
    type PerformanceFilters,
    type Range,
    type Route,
    type RouteIssue,
    type RouteSpans,
    type SlowTransaction,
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
    route: Route;
    issues: RouteIssue[];
    stats: Stats;
    series: StatPoint[];
    spans: RouteSpans;
    slowest: SlowTransaction[];
}>();

const { base, link, trace } = usePerformance(props);
const times = computed(() => props.series.map((p) => p.t));
const title = computed(() => `${props.route.method} ${props.route.name}`.trim());

const tiles = computed(() => [
    { label: 'Requests', value: count(props.stats.count) },
    { label: '5xx', value: percent(props.stats.errors / (props.stats.count || 1)) },
    { label: 'p50', value: duration(props.stats.p50) },
    { label: 'p95', value: duration(props.stats.p95) },
    { label: 'p99', value: duration(props.stats.p99) },
    { label: 'Total time', value: duration(props.stats.total_time) },
]);
</script>

<template>
    <Head :title="`${title} · ${project.name}`" />
    <ProjectNav
        :project="project"
        :tabs="tabs"
        active="requests"
        :environment="filters.environment"
        :period="filters.period"
        :environments="environments"
    />
    <Breadcrumbs :items="[{ label: 'Requests', href: link('/requests') }, { label: title }]" />

    <Card v-if="!stats.count" title="No data in this period">
        <p class="text-sm text-gray-600 dark:text-gray-400">
            This route had no requests in the period and environment.
        </p>
    </Card>

    <template v-else>
        <StatTiles :items="tiles" />
        <div class="grid gap-4 lg:grid-cols-3">
            <Card title="Throughput">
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

        <section v-if="spans.queries.length" class="flex flex-col gap-2">
            <h2 class="font-semibold">Queries</h2>
            <SpanGroupTable label="Query" :groups="spans.queries" :href="(g) => link(`/queries/${g.group_hash}`)" />
        </section>
        <section v-if="spans.outgoing_http.length" class="flex flex-col gap-2">
            <h2 class="font-semibold">Outgoing HTTP</h2>
            <SpanGroupTable label="Endpoint" :groups="spans.outgoing_http" />
        </section>
        <section v-if="spans.cache.length" class="flex flex-col gap-2">
            <h2 class="font-semibold">Cache</h2>
            <SpanGroupTable label="Key" :groups="spans.cache" show-op />
        </section>

        <section v-if="issues.length" class="flex flex-col gap-2">
            <h2 class="font-semibold">Issues on this route</h2>
            <p class="text-xs text-gray-500">Errors whose transaction is this route's path, every method.</p>
            <DataTable :columns="['Issue', 'Events', 'Last seen']">
                <tr v-for="i in issues" :key="i.issue_id">
                    <td class="max-w-0 min-w-64 px-4 py-2">
                        <Link :href="`${base}/issues/${i.issue_id}`" class="flex items-center gap-2 hover:underline">
                            <Badge :tone="levelTones[i.level] ?? 'gray'">{{ i.level }}</Badge>
                            <span class="truncate">{{ i.title }}</span>
                        </Link>
                    </td>
                    <td class="px-4 py-2 tabular-nums">{{ count(i.events) }}</td>
                    <td class="px-4 py-2 text-xs whitespace-nowrap"><RelativeTime :at="i.last_seen" /></td>
                </tr>
            </DataTable>
        </section>

        <section class="flex flex-col gap-2">
            <h2 class="font-semibold">Slowest requests</h2>
            <DataTable :columns="['When', 'Duration', 'Status', 'Environment', 'Trace']">
                <tr v-for="s in slowest" :key="s.trace_id + s.ts">
                    <td class="px-4 py-2 text-xs whitespace-nowrap"><RelativeTime :at="s.ts" /></td>
                    <td class="px-4 py-2"><DurationBadge :ms="s.duration_ms" :slow="300" :very-slow="1000" /></td>
                    <td class="px-4 py-2 tabular-nums">{{ s.http_status ?? '—' }}</td>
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
