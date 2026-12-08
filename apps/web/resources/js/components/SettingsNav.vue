<script setup lang="ts">
import { Link, usePage } from '@inertiajs/vue3';

const page = usePage();
const links = [
    { href: '/settings', label: 'Account' },
    { href: '/settings/two-factor', label: 'Two-factor authentication' },
];
</script>

<template>
    <nav class="flex gap-4 border-b border-gray-200 text-sm dark:border-gray-800">
        <Link
            v-for="link in links"
            :key="link.href"
            :href="link.href"
            class="-mb-px border-b-2 px-1 pb-2"
            :class="
                page.url === link.href
                    ? 'border-indigo-600 font-medium text-gray-900 dark:text-gray-100'
                    : 'border-transparent text-gray-600 hover:text-gray-900 dark:text-gray-400 dark:hover:text-gray-100'
            "
        >
            {{ link.label }}
        </Link>
    </nav>
</template>
