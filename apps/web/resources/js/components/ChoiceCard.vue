<script setup lang="ts">
import { Check } from '@lucide/vue';
import type { Component } from 'vue';

// A choice in a form as a card: a native checkbox or radio, hidden, with a
// title, a description and an optional icon. The card shows the state.
defineProps<{
    type?: 'checkbox' | 'radio';
    name?: string;
    value?: string | number;
    checked: boolean;
    title: string;
    description?: string;
    icon?: Component;
}>();
defineEmits<{ change: [] }>();
</script>

<template>
    <label
        class="group relative flex cursor-pointer items-start gap-3 rounded-lg border bg-card p-3 transition-colors hover:bg-muted/50 has-checked:border-primary has-checked:bg-primary/5 has-focus-visible:ring-3 has-focus-visible:ring-ring/40"
    >
        <input
            :type="type ?? 'checkbox'"
            :name="name"
            :value="value"
            :checked="checked"
            class="sr-only"
            @change="$emit('change')"
        />
        <span
            v-if="icon"
            class="flex size-8 shrink-0 items-center justify-center rounded-md bg-muted text-muted-foreground group-has-checked:bg-primary/15 group-has-checked:text-primary"
        >
            <component :is="icon" class="size-4" />
        </span>
        <span class="flex min-w-0 grow flex-col gap-0.5">
            <span class="text-sm font-medium">{{ title }}</span>
            <span v-if="description" class="text-xs text-muted-foreground">{{ description }}</span>
            <slot />
        </span>
        <span
            class="flex size-4 shrink-0 items-center justify-center border border-input text-primary-foreground group-has-checked:border-primary group-has-checked:bg-primary"
            :class="type === 'radio' ? 'rounded-full' : 'rounded-[4px]'"
        >
            <Check class="size-3 opacity-0 group-has-checked:opacity-100" />
        </span>
    </label>
</template>
