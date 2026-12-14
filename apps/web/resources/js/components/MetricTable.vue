<script setup lang="ts">
import { Link, usePage } from '@inertiajs/vue3';
import { ArrowDown } from '@lucide/vue';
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
    <div class="overflow-x-auto rounded-xl border bg-card">
        <table class="w-full text-left text-sm">
            <thead class="border-b bg-muted/40 text-xs text-muted-foreground">
                <tr>
                    <th
                        v-for="column in columns"
                        :key="column.label"
                        scope="col"
                        class="px-4 py-2.5 font-medium whitespace-nowrap"
                        :class="{ 'text-right': column.numeric }"
                        :aria-sort="column.sort && column.sort === current ? 'descending' : undefined"
                    >
                        <Link
                            v-if="column.sort"
                            :href="sortHref(column.sort)"
                            preserve-scroll
                            class="inline-flex items-center gap-1 hover:text-foreground"
                            :class="{ 'text-foreground': column.sort === current }"
                        >
                            {{ column.label }}
                            <ArrowDown v-if="column.sort === current" class="size-3.5" />
                        </Link>
                        <template v-else>{{ column.label }}</template>
                    </th>
                </tr>
            </thead>
            <tbody
                class="divide-y [&_td.text-right]:whitespace-nowrap [&>tr]:transition-colors [&>tr:hover]:bg-muted/40"
            >
                <slot />
            </tbody>
        </table>
    </div>
</template>
