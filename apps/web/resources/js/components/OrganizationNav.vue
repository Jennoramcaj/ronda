<script setup lang="ts">
import { Link, usePage } from '@inertiajs/vue3';
import { computed } from 'vue';

const page = usePage();
const org = computed(() => page.props.organization!);
const links = computed(() => [
    { href: `/orgs/${org.value.slug}/projects`, label: 'Projects' },
    { href: `/orgs/${org.value.slug}/members`, label: 'Members' },
    { href: `/orgs/${org.value.slug}/alerts`, label: 'Alerts' },
    { href: `/orgs/${org.value.slug}/settings`, label: 'Settings' },
]);
</script>

<template>
    <div class="flex flex-col gap-4">
        <h1 class="text-xl font-semibold">{{ org.name }}</h1>
        <nav class="flex gap-4 border-b border-gray-200 text-sm dark:border-gray-800">
            <Link
                v-for="link in links"
                :key="link.href"
                :href="link.href"
                class="-mb-px border-b-2 px-1 pb-2"
                :class="
                    page.url.startsWith(link.href)
                        ? 'border-indigo-600 font-medium text-gray-900 dark:text-gray-100'
                        : 'border-transparent text-gray-600 hover:text-gray-900 dark:text-gray-400 dark:hover:text-gray-100'
                "
            >
                {{ link.label }}
            </Link>
        </nav>
    </div>
</template>
