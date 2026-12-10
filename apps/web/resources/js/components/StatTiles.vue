<script setup lang="ts">
// The readout of a view: one band, one cell per measure.
defineProps<{ items: { label: string; value: string; hint?: string; tone?: 'error' }[] }>();
</script>

<template>
    <dl class="grid grid-cols-2 overflow-hidden rounded-xl border bg-card sm:grid-cols-3 lg:flex lg:divide-x">
        <div v-for="item in items" :key="item.label" class="min-w-0 flex-1 border-b px-5 py-4 lg:border-b-0">
            <dt class="text-xs text-muted-foreground">{{ item.label }}</dt>
            <dd
                class="mt-1 truncate text-2xl font-semibold tracking-tight tabular-nums"
                :class="{ 'text-data-error': item.tone === 'error' }"
                :title="item.hint"
            >
                {{ item.value }}
            </dd>
            <p v-if="item.hint" class="mt-0.5 truncate text-xs text-muted-foreground">{{ item.hint }}</p>
        </div>
    </dl>
</template>
