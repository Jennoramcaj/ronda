<script setup lang="ts">
import { Head, Link } from '@inertiajs/vue3';

import Card from '@/components/Card.vue';
import EmptyState from '@/components/EmptyState.vue';
import MetricTable from '@/components/MetricTable.vue';
import PageHeader from '@/components/PageHeader.vue';
import ViewFilters from '@/components/ViewFilters.vue';
import RelativeTime from '@/components/RelativeTime.vue';
import SqlBlock from '@/components/SqlBlock.vue';
import { usePerformance } from '@/composables/usePerformance';
import { count, duration, type PerformanceFilters, type Range, type RepeatRow } from '@/types/performance';

const props = defineProps<{
    project: { name: string; slug: string; platform: string; n_plus_one_threshold: number };
    filters: PerformanceFilters;
    range: Range;
    environments: string[];
    repeats: RepeatRow[];
}>();

const { base, link, trace } = usePerformance(props);

const columns = [
    { label: 'Transaction and query' },
    { label: 'Occurrences', sort: 'occurrences', numeric: true },
    { label: 'Repeats (avg / max)', sort: 'max_repeats', numeric: true },
    { label: 'Total time', sort: 'total_time', numeric: true },
    { label: 'Last seen', sort: 'last_seen' },
    { label: 'Example' },
];
</script>

<template>
    <Head :title="`N+1 · ${project.name}`" />
    <PageHeader title="N+1 queries">
        <ViewFilters :environment="filters.environment" :period="filters.period" :environments="environments" />
    </PageHeader>

    <p class="text-sm text-muted-foreground">
        A query run at least {{ project.n_plus_one_threshold }} times in one transaction (<Link
            :href="`${base}/settings`"
            class="underline"
            >change the threshold</Link
        >). Only transactions sent whole, as server SDKs like sentry-laravel do, are checked: streamed spans from the
        browser are not.
    </p>

    <EmptyState
        v-if="!repeats.length"
        title="No data in this period"
        description="No query repeated past the threshold. Try a longer period."
    />
    <MetricTable v-else :columns="columns" :sort="filters.sort" default-sort="occurrences">
        <tr v-for="r in repeats" :key="r.segment_name + r.group_hash" class="align-top">
            <td class="w-1/2 max-w-0 min-w-80 px-4 py-2.5">
                <span class="mb-1 block truncate font-mono text-xs font-semibold" :title="r.segment_name">{{
                    r.segment_name
                }}</span>
                <Link :href="link(`/queries/${r.group_hash}`)" class="block hover:underline"
                    ><SqlBlock :text="r.description" clamp
                /></Link>
            </td>
            <td class="px-4 py-2 text-right tabular-nums">{{ count(r.occurrences) }}</td>
            <td class="px-4 py-2 text-right tabular-nums">{{ r.avg_repeats.toFixed(1) }} / {{ r.max_repeats }}</td>
            <td class="px-4 py-2 text-right tabular-nums">{{ duration(r.total_time) }}</td>
            <td class="px-4 py-2 text-xs whitespace-nowrap"><RelativeTime :at="r.last_seen" /></td>
            <td class="px-4 py-2">
                <Link :href="trace(r.trace_id, r.trace_ts)" class="font-mono text-xs hover:underline">{{
                    r.trace_id.slice(0, 8)
                }}</Link>
            </td>
        </tr>
    </MetricTable>
</template>
