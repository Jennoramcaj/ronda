<script setup lang="ts">
// A row of mutually exclusive choices, each with an optional count: the list's quick filters.
defineProps<{ label: string; options: { value: string; label: string; count?: number }[] }>();
const model = defineModel<string>({ required: true });
</script>

<template>
    <div role="group" :aria-label="label" class="flex h-9 items-center gap-0.5 rounded-md border bg-card p-0.5">
        <button
            v-for="o in options"
            :key="o.value"
            type="button"
            :aria-pressed="model === o.value"
            class="flex h-full items-center gap-1.5 rounded px-2.5 text-sm transition-colors"
            :class="
                model === o.value
                    ? 'bg-accent font-medium text-foreground'
                    : 'text-muted-foreground hover:bg-accent/60 hover:text-foreground'
            "
            @click="model = o.value"
        >
            {{ o.label }}
            <span v-if="o.count" class="rounded bg-primary/15 px-1 font-mono text-[11px] text-primary tabular-nums">{{
                o.count > 999 ? '999+' : o.count
            }}</span>
        </button>
    </div>
</template>
