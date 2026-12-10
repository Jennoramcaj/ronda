<script setup lang="ts">
import { Head } from '@inertiajs/vue3';

import Card from '@/components/Card.vue';
import EmptyState from '@/components/EmptyState.vue';
import PageHeader from '@/components/PageHeader.vue';
import ViewFilters from '@/components/ViewFilters.vue';
import SpanGroupTable from '@/components/SpanGroupTable.vue';
import { usePerformance } from '@/composables/usePerformance';
import type { PerformanceFilters, Range, SpanGroup } from '@/types/performance';

const props = defineProps<{
    project: { name: string; slug: string; platform: string };
    filters: PerformanceFilters;
    range: Range;
    environments: string[];
    queries: SpanGroup[];
}>();

const { link } = usePerformance(props);
</script>

<template>
    <Head :title="`Queries · ${project.name}`" />
    <PageHeader
        title="Queries"
        description="The 100 queries with the most time spent, grouped by their SQL with the values replaced by ?."
    >
        <ViewFilters :environment="filters.environment" :period="filters.period" :environments="environments" />
    </PageHeader>

    <EmptyState
        v-if="!queries.length"
        title="No data in this period"
        description="Try a longer period or another environment."
    />
    <template v-else>
        <SpanGroupTable
            label="Query"
            :groups="queries"
            :sort="filters.sort"
            sortable
            show-routes
            :href="(g) => link(`/queries/${g.group_hash}`)"
        />
    </template>
</template>
