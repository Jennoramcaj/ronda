<script setup lang="ts">
// A route: its method as a small tag, then its path, as text.
defineProps<{ method: string; name: string }>();
</script>

<template>
    <span class="flex min-w-0 items-center gap-2 font-mono text-[13px]">
        <span
            v-if="method"
            class="shrink-0 rounded bg-secondary px-1.5 py-0.5 text-[11px] font-semibold text-secondary-foreground"
            >{{ method }}</span
        >
        <span class="truncate" :title="`${method} ${name}`">{{ name }}</span>
    </span>
</template>
