<script setup lang="ts">
// SQL, URLs and cache keys from the SDKs: always text, never markup.
withDefaults(defineProps<{ text: string; clamp?: boolean }>(), { clamp: false });
</script>

<template>
    <pre
        class="font-mono text-xs break-all whitespace-pre-wrap text-gray-800 dark:text-gray-200"
        :class="{ 'line-clamp-3': clamp }"
        >{{ text }}</pre>
</template>
