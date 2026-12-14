<script setup lang="ts">
import { Inbox } from '@lucide/vue';

// An empty view: what is missing and what to do about it.
defineProps<{ title: string; description?: string }>();
</script>

<template>
    <div class="flex flex-col items-center gap-2 rounded-xl border border-dashed bg-card/50 px-6 py-14 text-center">
        <Inbox class="size-8 text-muted-foreground/60" />
        <p class="font-medium">{{ title }}</p>
        <p v-if="description" class="max-w-md text-sm text-muted-foreground">{{ description }}</p>
        <div v-if="$slots.default" class="mt-2"><slot /></div>
    </div>
</template>
