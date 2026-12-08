<script setup lang="ts">
defineProps<{ title?: string; description?: string }>();
</script>

<template>
    <section class="rounded-lg border border-gray-200 bg-white p-6 dark:border-gray-800 dark:bg-gray-900">
        <header v-if="title" class="mb-4">
            <h2 class="text-base font-semibold text-gray-900 dark:text-gray-100">{{ title }}</h2>
            <p v-if="description" class="mt-1 text-sm text-gray-600 dark:text-gray-400">{{ description }}</p>
        </header>
        <slot />
    </section>
</template>
