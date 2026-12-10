<script setup lang="ts">
import { ChevronDown } from '@lucide/vue';
import { useId } from 'vue';

import { Label } from '@/components/ui/label';

// A native select, styled like the other inputs: it works inside <Form> and on every device.
defineProps<{
    label: string;
    name: string;
    options: { value: string; label: string }[];
    error?: string;
    hideLabel?: boolean;
}>();

const model = defineModel<string>();
const id = useId();
</script>

<template>
    <div class="flex flex-col gap-1.5">
        <Label :for="id" :class="{ 'sr-only': hideLabel }">{{ label }}</Label>
        <div class="relative">
            <select
                :id="id"
                v-model="model"
                :name="name"
                :aria-invalid="error ? 'true' : undefined"
                class="h-9 w-full cursor-pointer appearance-none rounded-md border border-input bg-card py-1 pr-8 pl-3 text-sm shadow-xs outline-none focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30"
            >
                <option v-for="option in options" :key="option.value" :value="option.value">{{ option.label }}</option>
            </select>
            <ChevronDown
                class="pointer-events-none absolute top-1/2 right-2.5 size-4 -translate-y-1/2 text-muted-foreground"
            />
        </div>
        <p v-if="error" class="text-sm text-destructive">{{ error }}</p>
    </div>
</template>
