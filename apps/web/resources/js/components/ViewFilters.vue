<script setup lang="ts">
import { router, usePage } from '@inertiajs/vue3';
import { computed } from 'vue';

import SelectField from '@/components/SelectField.vue';
import { periods } from '@/types/performance';

// Environment and period of the performance views, in the query string: changing one keeps the
// rest (the route of a detail page, the sort).
const props = defineProps<{ environment: string; period: string; environments: string[] }>();

const page = usePage();
const environmentOptions = computed(() => [
    { value: '', label: 'All environments' },
    ...props.environments.map((e) => ({ value: e === '' ? '(none)' : e, label: e === '' ? '(none)' : e })),
]);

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
    <div class="flex gap-2">
        <SelectField
            :model-value="environment"
            label="Environment"
            name="environment"
            hide-label
            :options="environmentOptions"
            @update:model-value="apply('environment', $event ?? '')"
        />
        <SelectField
            :model-value="period"
            label="Period"
            name="period"
            hide-label
            :options="periods"
            @update:model-value="apply('period', $event ?? '')"
        />
    </div>
</template>
