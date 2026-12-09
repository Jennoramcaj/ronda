<script setup lang="ts">
defineProps<{ items: { label: string; value: string; hint?: string }[] }>();
</script>

<template>
    <dl class="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-6">
        <div
            v-for="item in items"
            :key="item.label"
            class="rounded-lg border border-gray-200 bg-white px-4 py-3 dark:border-gray-800 dark:bg-gray-900"
        >
            <dt class="text-xs text-gray-600 dark:text-gray-400">{{ item.label }}</dt>
            <dd class="mt-1 text-lg font-semibold tabular-nums" :title="item.hint">{{ item.value }}</dd>
        </div>
    </dl>
</template>
