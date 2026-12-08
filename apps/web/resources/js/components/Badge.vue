<script setup lang="ts">
withDefaults(defineProps<{ tone?: 'gray' | 'indigo' | 'green' | 'amber' | 'red' }>(), { tone: 'gray' });
</script>

<template>
    <span
        class="inline-flex items-center rounded-full px-2 py-0.5 text-xs font-medium"
        :class="
            {
                gray: 'bg-gray-100 text-gray-700 dark:bg-gray-800 dark:text-gray-300',
                indigo: 'bg-indigo-100 text-indigo-800 dark:bg-indigo-950 dark:text-indigo-200',
                green: 'bg-green-100 text-green-800 dark:bg-green-950 dark:text-green-200',
                amber: 'bg-amber-100 text-amber-800 dark:bg-amber-950 dark:text-amber-200',
                red: 'bg-red-100 text-red-800 dark:bg-red-950 dark:text-red-200',
            }[tone]
        "
    >
        <slot />
    </span>
</template>
