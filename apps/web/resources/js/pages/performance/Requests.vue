<script setup lang="ts">
import { Head, Link } from '@inertiajs/vue3';
import { ArrowUpRight, Globe, SquareTerminal, TriangleAlert } from '@lucide/vue';
import { computed } from 'vue';

import EmptyState from '@/components/EmptyState.vue';
import MethodTag from '@/components/MethodTag.vue';
import MetricTable from '@/components/MetricTable.vue';
import PageHeader from '@/components/PageHeader.vue';
import RequestCharts from '@/components/RequestCharts.vue';
import SearchField from '@/components/SearchField.vue';
import ViewFilters from '@/components/ViewFilters.vue';
import { usePerformance } from '@/composables/usePerformance';
import {
    count,
    duration,
    type PerformanceFilters,
    type Range,
    type RouteRow,
    type StatPoint,
    type Stats,
    type UserRow,
} from '@/types/performance';

// The requests of a project, or its console commands (kind): the same page, the commands without methods
// and status classes.
const props = defineProps<{
    kind: 'requests' | 'commands';
    project: { name: string; slug: string; platform: string };
    filters: PerformanceFilters;
    range: Range;
    environments: string[];
    users: UserRow[];
    overview: Stats;
    series: StatPoint[];
    routes: RouteRow[];
}>();

const { link } = usePerformance(props);
const commands = computed(() => props.kind === 'commands');
const title = computed(() => (commands.value ? 'Commands' : 'Requests'));
const detail = (r: RouteRow) =>
    commands.value
        ? link('/commands/command', { name: r.name })
        : link('/requests/route', { method: r.method, name: r.name });

const columns = computed(() =>
    commands.value
        ? [
              { label: 'Command', sort: 'path' },
              { label: 'Runs', sort: 'requests', numeric: true },
              { label: 'Failed', sort: 'errors', numeric: true },
              { label: 'p50', sort: 'p50', numeric: true },
              { label: 'p95', sort: 'p95', numeric: true },
              { label: '' },
          ]
        : [
              { label: 'Method', sort: 'method' },
              { label: 'Path', sort: 'path' },
              { label: '1/2/3xx', sort: 'ok', numeric: true },
              { label: '4xx', sort: '4xx', numeric: true },
              { label: '5xx', sort: '5xx', numeric: true },
              { label: 'Total', sort: 'requests', numeric: true },
              { label: 'Avg', sort: 'avg', numeric: true },
              { label: 'p95', sort: 'p95', numeric: true },
              { label: '' },
          ],
);
</script>

<template>
    <Head :title="`${title} · ${project.name}`" />
    <PageHeader :title="title">
        <ViewFilters
            :environment="filters.environment"
            :period="filters.period"
            :environments="environments"
            :user="filters.user"
            :users="commands ? undefined : users"
        />
    </PageHeader>

    <EmptyState
        v-if="!overview.count && !filters.query"
        :title="`No ${kind} in this period`"
        :description="
            filters.user && !commands
                ? 'This user made no requests in this period.'
                : 'Try a longer period or another environment.'
        "
    />

    <template v-else>
        <RequestCharts :series="series" :stats="overview" :step="range.step" :commands="commands" />

        <div class="mt-2 flex flex-wrap items-center justify-between gap-3">
            <h2 class="flex items-center gap-2 text-lg font-semibold">
                <component :is="commands ? SquareTerminal : Globe" class="size-4 text-muted-foreground" />
                {{ routes.length }}{{ routes.length === 100 ? '+' : '' }} {{ commands ? 'Commands' : 'Routes' }}
            </h2>
            <SearchField :query="filters.query" :placeholder="commands ? 'Search commands' : 'Search routes'" />
        </div>
        <MetricTable v-if="commands" :columns="columns" :sort="filters.sort" default-sort="total_time">
            <tr v-for="r in routes" :key="r.name">
                <td class="max-w-0 min-w-72 px-4 py-2.5">
                    <Link :href="detail(r)" class="flex items-center gap-2 font-mono text-[13px] hover:underline">
                        <SquareTerminal class="size-3.5 shrink-0 text-muted-foreground" />
                        <span class="truncate" :title="r.name">{{ r.name }}</span>
                    </Link>
                </td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ count(r.count) }}</td>
                <td class="px-4 py-2.5 text-right tabular-nums">
                    <span v-if="r.errors" class="inline-flex items-center gap-1 text-data-error">
                        <TriangleAlert class="size-3.5" />{{ count(r.errors) }}
                    </span>
                    <span v-else class="text-muted-foreground">0</span>
                </td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ duration(r.p50) }}</td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ duration(r.p95) }}</td>
                <td class="w-10 px-2 py-2.5">
                    <Link
                        :href="detail(r)"
                        class="flex size-7 items-center justify-center rounded-md border text-muted-foreground hover:text-foreground"
                        :aria-label="`Open ${r.name}`"
                        ><ArrowUpRight class="size-3.5"
                    /></Link>
                </td>
            </tr>
            <tr v-if="!routes.length">
                <td colspan="6" class="px-4 py-8 text-center text-sm text-muted-foreground">No commands match.</td>
            </tr>
        </MetricTable>
        <MetricTable v-else :columns="columns" :sort="filters.sort" default-sort="total_time">
            <tr v-for="r in routes" :key="r.method + ' ' + r.name">
                <td class="w-24 px-4 py-2.5"><MethodTag :method="r.method" /></td>
                <td class="max-w-0 min-w-72 px-4 py-2.5">
                    <Link
                        :href="link('/requests/route', { method: r.method, name: r.name })"
                        class="flex items-center gap-2 font-mono text-[13px] hover:underline"
                    >
                        <Globe class="size-3.5 shrink-0 text-muted-foreground" />
                        <span class="truncate" :title="r.name">{{ r.name }}</span>
                    </Link>
                </td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ count(r.status_ok) }}</td>
                <td class="px-4 py-2.5 text-right tabular-nums">
                    <span v-if="r.status_4xx" class="inline-flex items-center gap-1 text-data-warn">
                        <TriangleAlert class="size-3.5" />{{ count(r.status_4xx) }}
                    </span>
                    <span v-else class="text-muted-foreground">0</span>
                </td>
                <td class="px-4 py-2.5 text-right tabular-nums">
                    <span v-if="r.status_5xx" class="inline-flex items-center gap-1 text-data-error">
                        <TriangleAlert class="size-3.5" />{{ count(r.status_5xx) }}
                    </span>
                    <span v-else class="text-muted-foreground">0</span>
                </td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ count(r.count) }}</td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ duration(r.avg) }}</td>
                <td class="px-4 py-2.5 text-right tabular-nums">{{ duration(r.p95) }}</td>
                <td class="w-10 px-2 py-2.5">
                    <Link
                        :href="link('/requests/route', { method: r.method, name: r.name })"
                        class="flex size-7 items-center justify-center rounded-md border text-muted-foreground hover:text-foreground"
                        :aria-label="`Open ${r.method} ${r.name}`"
                        ><ArrowUpRight class="size-3.5"
                    /></Link>
                </td>
            </tr>
            <tr v-if="!routes.length">
                <td colspan="9" class="px-4 py-8 text-center text-sm text-muted-foreground">No routes match.</td>
            </tr>
        </MetricTable>
    </template>
</template>
