<script setup lang="ts">
import { router, usePage } from '@inertiajs/vue3';
import { computed } from 'vue';

import SelectField from '@/components/SelectField.vue';
import UserSelect from '@/components/UserSelect.vue';
import { periods, type UserRow } from '@/types/performance';

// Environment, user and period of the performance views, in the query string: changing one keeps the
// rest (the route of a detail page, the sort). The user filter shows only where a view reads it.
const props = defineProps<{
    environment: string;
    period: string;
    environments: string[];
    user?: string;
    users?: UserRow[];
}>();

const page = usePage();
const environmentOptions = computed(() => [
    { value: '', label: 'All environments' },
    ...props.environments.map((e) => ({ value: e === '' ? '(none)' : e, label: e === '' ? '(none)' : e })),
]);

function apply(key: 'environment' | 'period' | 'user', value: string) {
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
    <div class="flex flex-wrap items-center gap-2">
        <UserSelect v-if="users" :users="users" :model-value="user ?? ''" @update:model-value="apply('user', $event)" />
        <SelectField
            :model-value="environment"
            label="Environment"
            name="environment"
            hide-label
            :options="environmentOptions"
            @update:model-value="apply('environment', $event ?? '')"
        />
        <div role="group" aria-label="Period" class="flex h-9 items-center gap-0.5 rounded-md border bg-card p-0.5">
            <button
                v-for="p in periods"
                :key="p.value"
                type="button"
                :aria-pressed="p.value === period"
                :title="p.label"
                class="h-full rounded px-2.5 font-mono text-xs uppercase transition-colors"
                :class="
                    p.value === period
                        ? 'bg-primary font-semibold text-primary-foreground'
                        : 'text-muted-foreground hover:bg-accent hover:text-foreground'
                "
                @click="apply('period', p.value)"
            >
                {{ p.value }}
            </button>
        </div>
    </div>
</template>
