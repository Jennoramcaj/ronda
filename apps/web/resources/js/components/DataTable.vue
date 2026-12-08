<script setup lang="ts">
defineProps<{ columns: string[] }>();
</script>

<template>
    <div class="overflow-x-auto rounded-lg border border-gray-200 dark:border-gray-800">
        <table class="w-full text-left text-sm">
            <thead class="bg-gray-50 text-xs text-gray-600 uppercase dark:bg-gray-900 dark:text-gray-400">
                <tr>
                    <th v-for="column in columns" :key="column" scope="col" class="px-4 py-2 font-medium">
                        {{ column }}
                    </th>
                </tr>
            </thead>
            <tbody class="divide-y divide-gray-200 bg-white dark:divide-gray-800 dark:bg-gray-950">
                <slot />
            </tbody>
        </table>
    </div>
</template>
