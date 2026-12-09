<script setup lang="ts">
import { Head } from '@inertiajs/vue3';

import Card from '@/components/Card.vue';
import ProjectNav from '@/components/ProjectNav.vue';
import SpanGroupTable from '@/components/SpanGroupTable.vue';
import { usePerformance } from '@/composables/usePerformance';
import type { PerformanceFilters, Range, SpanGroup, Tabs } from '@/types/performance';

const props = defineProps<{
    project: { name: string; slug: string; platform: string };
    filters: PerformanceFilters;
    range: Range;
    tabs: Tabs;
    environments: string[];
    queries: SpanGroup[];
}>();

const { link } = usePerformance(props);
</script>

<template>
    <Head :title="`Queries · ${project.name}`" />
    <ProjectNav
        :project="project"
        :tabs="tabs"
        active="queries"
        :environment="filters.environment"
        :period="filters.period"
        :environments="environments"
    />

    <Card v-if="!queries.length" title="No data in this period">
        <p class="text-sm text-gray-600 dark:text-gray-400">Try a longer period or another environment.</p>
    </Card>
    <template v-else>
        <p class="text-xs text-gray-500">The 100 queries with the most time spent, as their normalized SQL.</p>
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
