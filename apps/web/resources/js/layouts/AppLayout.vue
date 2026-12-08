<script setup lang="ts">
import { Link, usePage } from '@inertiajs/vue3';

import StatusMessage from '@/components/StatusMessage.vue';

const page = usePage();
</script>

<template>
    <div class="min-h-screen bg-gray-50 text-gray-900 dark:bg-gray-950 dark:text-gray-100">
        <header class="border-b border-gray-200 bg-white dark:border-gray-800 dark:bg-gray-900">
            <div class="mx-auto flex h-14 max-w-6xl items-center justify-between px-4">
                <Link href="/" class="font-semibold">{{ page.props.name }}</Link>
                <nav v-if="page.props.auth.user" class="flex items-center gap-4 text-sm">
                    <Link href="/settings">{{ page.props.auth.user.name }}</Link>
                    <Link href="/logout" method="post" as="button">Log out</Link>
                </nav>
            </div>
        </header>
        <main class="mx-auto flex max-w-6xl flex-col gap-6 px-4 py-8">
            <StatusMessage />
            <slot />
        </main>
    </div>
</template>
