<script setup lang="ts">
import { Head } from '@inertiajs/vue3';
import { computed } from 'vue';

import Card from '@/components/Card.vue';
import EmptyState from '@/components/EmptyState.vue';
import MetricTable from '@/components/MetricTable.vue';
import PageHeader from '@/components/PageHeader.vue';
import ViewFilters from '@/components/ViewFilters.vue';
import SqlBlock from '@/components/SqlBlock.vue';
import StatTiles from '@/components/StatTiles.vue';
import { type CacheKey, count, duration, percent, type PerformanceFilters, type Range } from '@/types/performance';

const props = defineProps<{
    project: { name: string; slug: string; platform: string };
    filters: PerformanceFilters;
    range: Range;
    environments: string[];
    total: CacheKey;
    keys: CacheKey[];
}>();

const tiles = computed(() => [
    { label: 'Hit rate', value: percent(props.total.hit_rate) },
    { label: 'Reads', value: count(props.total.reads) },
    { label: 'Writes', value: count(props.total.writes) },
    { label: 'Deletes', value: count(props.total.deletes) },
    { label: 'Total time', value: duration(props.total.total_time) },
]);

const columns = [
    { label: 'Key' },
    { label: 'Hit rate', sort: 'hit_rate', numeric: true },
    { label: 'Reads', sort: 'reads', numeric: true },
    { label: 'Writes', sort: 'writes', numeric: true },
    { label: 'Deletes', numeric: true },
    { label: 'Total time', sort: 'total_time', numeric: true },
];

const tone = (rate: number | null) =>
    rate == null ? '' : rate < 0.5 ? 'text-destructive' : rate < 0.8 ? 'text-data-warn' : '';
</script>

<template>
    <Head :title="`Cache · ${project.name}`" />
    <PageHeader title="Cache" description="Cache operations by key, ids replaced.">
        <ViewFilters :environment="filters.environment" :period="filters.period" :environments="environments" />
    </PageHeader>

    <EmptyState
        v-if="!keys.length"
        title="No data in this period"
        description="Try a longer period or another environment."
    />
    <template v-else>
        <StatTiles :items="tiles" />
        <p class="text-xs text-muted-foreground">
            Keys with their ids replaced, every operation on a key together; the lowest hit rate first. Reads are
            cache.get, writes cache.put, deletes cache.remove and cache.flush.
        </p>
        <MetricTable :columns="columns" :sort="filters.sort" default-sort="hit_rate">
            <tr v-for="k in keys" :key="k.key">
                <td class="w-1/2 max-w-0 min-w-80 px-4 py-2.5"><SqlBlock :text="k.key" clamp /></td>
                <td class="px-4 py-2 text-right tabular-nums" :class="tone(k.hit_rate)">{{ percent(k.hit_rate) }}</td>
                <td class="px-4 py-2 text-right tabular-nums">{{ count(k.reads) }}</td>
                <td class="px-4 py-2 text-right tabular-nums">{{ count(k.writes) }}</td>
                <td class="px-4 py-2 text-right tabular-nums">{{ count(k.deletes) }}</td>
                <td class="px-4 py-2 text-right tabular-nums">{{ duration(k.total_time) }}</td>
            </tr>
        </MetricTable>
    </template>
</template>
