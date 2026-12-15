<script setup lang="ts">
import { Head, Link } from '@inertiajs/vue3';
import { computed } from 'vue';

import Badge from '@/components/Badge.vue';
import BackLink from '@/components/BackLink.vue';
import Card from '@/components/Card.vue';
import EmptyState from '@/components/EmptyState.vue';
import DataTable from '@/components/DataTable.vue';
import DurationBadge from '@/components/DurationBadge.vue';
import PageHeader from '@/components/PageHeader.vue';
import ViewFilters from '@/components/ViewFilters.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import SpanGroupTable from '@/components/SpanGroupTable.vue';
import RequestCharts from '@/components/RequestCharts.vue';
import RouteRequests from '@/components/RouteRequests.vue';
import StatTiles from '@/components/StatTiles.vue';
import { usePerformance } from '@/composables/usePerformance';
import { levelTones } from '@/types/issues';
import {
    count,
    duration,
    percent,
    type PerformanceFilters,
    type Range,
    type RequestCounts,
    type RequestFilter,
    type RequestRow,
    type Route,
    type RouteIssue,
    type RouteSpans,
    type SlowTransaction,
    type StatPoint,
    type Stats,
    type UserRow,
} from '@/types/performance';

// A route of the requests, or a console command (kind): the same page.
const props = defineProps<{
    kind: 'requests' | 'commands';
    project: { name: string; slug: string; platform: string };
    filters: PerformanceFilters;
    range: Range;
    environments: string[];
    route: Route;
    issues: RouteIssue[];
    stats: Stats;
    series: StatPoint[];
    spans: RouteSpans;
    transactions: SlowTransaction[];
    users: UserRow[];
    /** The requests of a route; a command has its latest runs (transactions). */
    requests?: RequestRow[];
    requestCounts?: RequestCounts;
    requestFilter?: RequestFilter;
    morePages?: boolean;
}>();

const { base, link, trace } = usePerformance(props);
const title = computed(() => `${props.route.method} ${props.route.name}`.trim());
const commands = computed(() => props.kind === 'commands');

const tiles = computed(() => [
    { label: commands.value ? 'Runs' : 'Requests', value: count(props.stats.count) },
    {
        label: commands.value ? 'Failed runs' : 'Server errors (5xx)',
        value: percent(props.stats.errors / (props.stats.count || 1)),
        tone: props.stats.errors > 0 ? ('error' as const) : undefined,
    },
    { label: 'Median', value: duration(props.stats.p50) },
    { label: '95th percentile', value: duration(props.stats.p95) },
    { label: '99th percentile', value: duration(props.stats.p99) },
    { label: 'Time spent', value: duration(props.stats.total_time) },
]);
</script>

<template>
    <Head :title="`${title} · ${project.name}`" />
    <PageHeader :title="title">
        <template #above
            ><BackLink
                :href="link(commands ? '/commands' : '/requests')"
                :label="commands ? 'All commands' : 'All routes'"
        /></template>
        <ViewFilters
            :environment="filters.environment"
            :period="filters.period"
            :environments="environments"
            :user="filters.user"
            :users="commands ? undefined : users"
        />
    </PageHeader>

    <EmptyState
        v-if="!stats.count"
        :title="commands ? 'No runs in this period' : 'No requests in this period'"
        :description="`This ${commands ? 'command' : 'route'} had no ${commands ? 'runs' : 'requests'} in the period and environment you picked.`"
    />

    <template v-else>
        <StatTiles :items="tiles" />
        <RequestCharts :series="series" :stats="stats" :step="range.step" :commands="commands" />

        <RouteRequests
            v-if="requests && requestCounts && requestFilter"
            :requests="requests"
            :counts="requestCounts"
            :filter="requestFilter"
            :more="!!morePages"
            :stats="stats"
            :query="filters.query"
            :trace="trace"
        />

        <section v-if="spans.queries.length" class="flex flex-col gap-2">
            <h2 class="text-base font-semibold">Queries</h2>
            <SpanGroupTable
                label="Query"
                :groups="spans.queries"
                queries
                :href="(g) => link(`/queries/${g.group_hash}`)"
            />
        </section>
        <section v-if="spans.outgoing_http.length" class="flex flex-col gap-2">
            <h2 class="text-base font-semibold">Outgoing HTTP</h2>
            <SpanGroupTable label="Endpoint" :groups="spans.outgoing_http" />
        </section>
        <section v-if="spans.cache.length" class="flex flex-col gap-2">
            <h2 class="text-base font-semibold">Cache</h2>
            <SpanGroupTable label="Key" :groups="spans.cache" show-op />
        </section>

        <section v-if="issues.length" class="flex flex-col gap-2">
            <h2 class="text-base font-semibold">Issues on this {{ commands ? 'command' : 'route' }}</h2>
            <p class="text-xs text-muted-foreground">
                Errors whose transaction is this {{ commands ? 'command' : "route's path, every method" }}.
            </p>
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

        <section v-if="commands" class="flex flex-col gap-2">
            <h2 class="text-base font-semibold">Latest runs</h2>
            <DataTable :columns="['When', 'Duration', 'Status', 'Environment', 'Trace']">
                <tr v-for="s in transactions" :key="s.trace_id + s.ts">
                    <td class="px-4 py-2 text-xs whitespace-nowrap"><RelativeTime :at="s.ts" /></td>
                    <td class="px-4 py-2"><DurationBadge :ms="s.duration_ms" :slow="300" :very-slow="1000" /></td>
                    <td v-if="commands" class="px-4 py-2">
                        <Badge :tone="!s.status || s.status === 'ok' ? 'green' : 'red'">{{ s.status || 'ok' }}</Badge>
                    </td>
                    <td v-else class="px-4 py-2 tabular-nums">{{ s.http_status ?? '—' }}</td>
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
