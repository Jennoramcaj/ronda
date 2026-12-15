<script setup lang="ts">
import { router, usePage } from '@inertiajs/vue3';
import { computed } from 'vue';

import PeriodSelect from '@/components/PeriodSelect.vue';
import { forgetFilter } from '@/composables/useRange';
import SelectField from '@/components/SelectField.vue';
import UserSelect from '@/components/UserSelect.vue';
import { periods, type Range, type UserRow } from '@/types/performance';

// Environment, user and period of the performance views, in the query string: changing one keeps the
// rest (the route of a detail page, the sort). The user filter shows only where a view reads it.
const props = defineProps<{
    environment: string;
    period: string;
    environments: string[];
    user?: string;
    users?: UserRow[];
    /** The queries view: its connections, and the one chosen. */
    connection?: string;
    connections?: string[];
}>();

const page = usePage();
// Every view with these filters has its range as a prop: a preset, or the custom range of a selection.
const range = computed(
    () => (page.props.range as Range | undefined) ?? { period: props.period, start: '', end: '', step: 0 },
);
const environmentOptions = computed(() => [
    { value: '', label: 'All environments' },
    ...props.environments.map((e) => ({ value: e === '' ? '(none)' : e, label: e === '' ? '(none)' : e })),
]);

const connectionOptions = computed(() => [
    { value: '', label: 'All connections' },
    ...(props.connections ?? []).map((c) => ({ value: c, label: c })),
]);

function apply(key: 'environment' | 'user' | 'connection', value: string) {
    const url = new URL(page.url, 'http://localhost');
    if (!value) {
        forgetFilter(key);
    }
    if (value) {
        url.searchParams.set(key, value);
    } else {
        url.searchParams.delete(key);
    }
    router.get(url.pathname + url.search, {}, { preserveScroll: true, replace: true });
}
</script>

<template>
    <Teleport to="#page-filters" defer>
        <div class="flex items-center gap-2">
            <SelectField
                v-if="connections?.length"
                :model-value="connection ?? ''"
                label="Connection"
                name="connection"
                hide-label
                :options="connectionOptions"
                @update:model-value="apply('connection', $event ?? '')"
            />
            <UserSelect
                v-if="users"
                :users="users"
                :model-value="user ?? ''"
                @update:model-value="apply('user', $event)"
            />
            <SelectField
                :model-value="environment"
                label="Environment"
                name="environment"
                hide-label
                :options="environmentOptions"
                @update:model-value="apply('environment', $event ?? '')"
            />
            <PeriodSelect :periods="periods" :range="range" />
        </div>
    </Teleport>
</template>
