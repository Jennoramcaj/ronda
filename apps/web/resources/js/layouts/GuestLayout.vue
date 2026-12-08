<script setup lang="ts">
import { usePage } from '@inertiajs/vue3';

import StatusMessage from '@/components/StatusMessage.vue';

const page = usePage();
</script>

<template>
    <div
        class="flex min-h-screen flex-col items-center justify-center gap-6 bg-gray-50 px-4 py-12 text-gray-900 dark:bg-gray-950 dark:text-gray-100"
    >
        <p class="text-lg font-semibold text-gray-900 dark:text-gray-100">{{ page.props.name }}</p>
        <main class="flex w-full max-w-sm flex-col gap-4">
            <StatusMessage />
            <div class="rounded-lg border border-gray-200 bg-white p-6 dark:border-gray-800 dark:bg-gray-900">
                <slot />
            </div>
        </main>
    </div>
</template>
