<script setup lang="ts">
import { CircleCheck } from '@lucide/vue';

// A dashboard card: a tag, a sentence about the period, then its list, or a calm check when it's empty.
defineProps<{ tag: string; title: string; empty?: boolean; tone?: 'error' }>();
</script>

<template>
    <section class="flex min-h-80 min-w-0 flex-col rounded-xl border bg-card p-5" :aria-label="tag">
        <span
            class="self-start rounded px-2 py-0.5 font-mono text-[11px] tracking-wider uppercase"
            :class="tone === 'error' ? 'bg-data-error/15 text-data-error' : 'bg-muted'"
            >{{ tag }}</span
        >
        <h3 class="mt-3 text-xl leading-snug font-semibold">{{ title }}</h3>
        <div v-if="empty" class="flex flex-1 flex-col items-center justify-center gap-6 py-6">
            <span
                class="flex size-28 items-center justify-center rounded-full border-2 border-dashed border-data-ok/30"
            >
                <CircleCheck class="size-12 text-data-ok/70" stroke-width="1.25" />
            </span>
            <span class="flex items-center gap-1.5 self-end font-mono text-xs text-data-ok uppercase">
                <CircleCheck class="size-3.5" /> No actions
            </span>
        </div>
        <div v-else class="mt-4 flex flex-1 flex-col gap-2"><slot /></div>
    </section>
</template>
