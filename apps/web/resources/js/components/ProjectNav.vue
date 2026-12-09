<script setup lang="ts">
import { Link, router, usePage } from '@inertiajs/vue3';
import { computed } from 'vue';

import Badge from '@/components/Badge.vue';
import SelectField from '@/components/SelectField.vue';
import { periods, type Tabs, withFilters } from '@/types/performance';

export type Tab = 'issues' | 'requests' | 'queries' | 'n-plus-one' | 'outgoing-http' | 'cache';

const props = defineProps<{
    project: { name: string; slug: string; platform: string };
    tabs: Tabs;
    active: Tab;
    /** Environment and period of the query string, shared between the tabs. */
    environment?: string;
    period?: string;
    /** Without them, the filters are not shown (the issue list has its own). */
    environments?: string[];
}>();

const page = usePage();
const base = computed(() => `/orgs/${page.props.organization!.slug}/projects/${props.project.slug}`);
const shared = computed(() => ({ environment: props.environment ?? '', period: props.period ?? '' }));

const links = computed(() =>
    [
        { tab: 'issues', label: 'Issues', path: '', shown: true },
        { tab: 'requests', label: 'Requests', path: '/requests', shown: props.tabs.requests },
        { tab: 'queries', label: 'Queries', path: '/queries', shown: props.tabs.queries },
        { tab: 'n-plus-one', label: 'N+1', path: '/n-plus-one', shown: props.tabs.n_plus_one },
        { tab: 'outgoing-http', label: 'Outgoing HTTP', path: '/outgoing-http', shown: props.tabs.outgoing_http },
        { tab: 'cache', label: 'Cache', path: '/cache', shown: props.tabs.cache },
    ].filter((l) => l.shown || l.tab === props.active),
);

const environmentOptions = computed(() => [
    { value: '', label: 'All environments' },
    ...(props.environments ?? []).map((e) => ({ value: e === '' ? '(none)' : e, label: e === '' ? '(none)' : e })),
]);

// A filter change keeps the rest of the query string: the route of a detail page, the sort.
function apply(key: 'environment' | 'period', value: string) {
    const url = new URL(page.url, 'http://localhost');
    if (value) {
        url.searchParams.set(key, value);
    } else {
        url.searchParams.delete(key);
    }
    router.get(url.pathname + url.search, {}, { preserveScroll: true, replace: true });
}
</script>

<template>
    <div class="flex flex-col gap-4">
        <div class="flex items-center justify-between">
            <h1 class="flex items-center gap-2 text-xl font-semibold">
                {{ project.name }} <Badge>{{ project.platform }}</Badge>
            </h1>
            <span class="flex gap-4 text-sm">
                <Link :href="`${base}/alerts`" class="underline">Alerts</Link>
                <Link :href="`${base}/settings`" class="underline">Settings</Link>
            </span>
        </div>
        <div class="flex flex-wrap items-end justify-between gap-3 border-b border-gray-200 dark:border-gray-800">
            <nav class="-mb-px flex flex-wrap gap-1 text-sm" aria-label="Project views">
                <Link
                    v-for="l in links"
                    :key="l.tab"
                    :href="withFilters(base + l.path, shared)"
                    class="border-b-2 px-3 py-2 font-medium"
                    :class="
                        l.tab === active
                            ? 'border-indigo-600 text-indigo-700 dark:border-indigo-400 dark:text-indigo-300'
                            : 'border-transparent text-gray-600 hover:text-gray-900 dark:text-gray-400 dark:hover:text-gray-100'
                    "
                    :aria-current="l.tab === active ? 'page' : undefined"
                    >{{ l.label }}</Link
                >
            </nav>
            <div v-if="environments" class="flex gap-3 pb-2">
                <SelectField
                    :model-value="environment ?? ''"
                    label="Environment"
                    name="environment"
                    hide-label
                    :options="environmentOptions"
                    @update:model-value="apply('environment', $event ?? '')"
                />
                <SelectField
                    :model-value="period ?? '24h'"
                    label="Period"
                    name="period"
                    hide-label
                    :options="periods"
                    @update:model-value="apply('period', $event ?? '')"
                />
            </div>
        </div>
    </div>
</template>
