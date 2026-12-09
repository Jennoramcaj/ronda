<script setup lang="ts">
import { Link } from '@inertiajs/vue3';

defineProps<{ items: { label: string; href?: string }[] }>();
</script>

<template>
    <nav aria-label="Breadcrumb" class="text-sm text-gray-600 dark:text-gray-400">
        <ol class="flex flex-wrap items-center gap-1">
            <li v-for="(item, i) in items" :key="i" class="flex min-w-0 items-center gap-1">
                <span v-if="i > 0" aria-hidden="true">/</span>
                <Link v-if="item.href" :href="item.href" class="hover:underline">{{ item.label }}</Link>
                <span v-else class="truncate font-medium text-gray-900 dark:text-gray-100" aria-current="page">{{
                    item.label
                }}</span>
            </li>
        </ol>
    </nav>
</template>
