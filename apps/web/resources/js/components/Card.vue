<script setup lang="ts">
defineProps<{ title?: string; description?: string; flush?: boolean }>();
</script>

<template>
    <section class="rounded-xl border bg-card text-card-foreground">
        <header
            v-if="title || $slots.actions"
            class="flex items-start justify-between gap-4 px-5 pt-4"
            :class="{ 'pb-3': flush }"
        >
            <div class="min-w-0">
                <h2 v-if="title" class="text-sm font-semibold">{{ title }}</h2>
                <p v-if="description" class="mt-0.5 text-sm text-muted-foreground">{{ description }}</p>
            </div>
            <div v-if="$slots.actions" class="flex shrink-0 items-center gap-2"><slot name="actions" /></div>
        </header>
        <div :class="flush ? '' : 'p-5'"><slot /></div>
    </section>
</template>
