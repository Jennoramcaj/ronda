<script setup lang="ts">
import { Link, usePage } from '@inertiajs/vue3';
import { computed } from 'vue';

export interface MetricColumn {
    label: string;
    /** The server's sort value for this column, when it can be sorted. */
    sort?: string;
    numeric?: boolean;
}

const props = defineProps<{ columns: MetricColumn[]; sort?: string; defaultSort?: string }>();

const page = usePage();
const current = computed(() => props.sort || props.defaultSort);

function sortHref(sort: string): string {
    const url = new URL(page.url, 'http://localhost');
    url.searchParams.set('sort', sort);
    return url.pathname + url.search;
}
</script>

<template>
    <div class="overflow-x-auto rounded-lg border border-gray-200 dark:border-gray-800">
        <table class="w-full text-left text-sm">
            <thead class="bg-gray-50 text-xs text-gray-600 uppercase dark:bg-gray-900 dark:text-gray-400">
                <tr>
                    <th
                        v-for="column in columns"
                        :key="column.label"
                        scope="col"
                        class="px-4 py-2 font-medium whitespace-nowrap"
                        :class="{ 'text-right': column.numeric }"
                        :aria-sort="column.sort && column.sort === current ? 'descending' : undefined"
                    >
                        <Link
                            v-if="column.sort"
                            :href="sortHref(column.sort)"
                            preserve-scroll
                            class="hover:text-gray-900 dark:hover:text-gray-100"
                            :class="{ 'text-gray-900 underline dark:text-gray-100': column.sort === current }"
                            >{{ column.label }}</Link
                        >
                        <template v-else>{{ column.label }}</template>
                    </th>
                </tr>
            </thead>
            <tbody class="divide-y divide-gray-200 bg-white dark:divide-gray-800 dark:bg-gray-950">
                <slot />
            </tbody>
        </table>
    </div>
</template>
