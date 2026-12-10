<script setup lang="ts">
// Tones: gray neutral, indigo informative (environments), green ok, amber warning, red error.
withDefaults(defineProps<{ tone?: 'gray' | 'indigo' | 'green' | 'amber' | 'red' }>(), { tone: 'gray' });
</script>

<template>
    <span
        class="inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-xs font-medium whitespace-nowrap ring-1 ring-inset"
        :class="
            {
                gray: 'bg-secondary text-secondary-foreground ring-border',
                indigo: 'bg-data-info/10 text-data-info ring-data-info/25',
                green: 'bg-data-ok/10 text-data-ok ring-data-ok/25',
                amber: 'bg-data-warn/10 text-data-warn ring-data-warn/25',
                red: 'bg-data-error/10 text-data-error ring-data-error/25',
            }[tone]
        "
    >
        <slot />
    </span>
</template>
