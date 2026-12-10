<script setup lang="ts">
import { useId } from 'vue';

import { Label } from '@/components/ui/label';

defineProps<{
    label: string;
    name: string;
    type?: string;
    error?: string;
    hint?: string;
    autocomplete?: string;
    defaultValue?: string | number;
    required?: boolean;
    readonly?: boolean;
    autofocus?: boolean;
    inputmode?: 'numeric' | 'text' | 'email' | 'url';
    placeholder?: string;
}>();

const model = defineModel<string>();
const id = useId();
</script>

<template>
    <div class="flex flex-col gap-1.5">
        <Label :for="id">{{ label }}</Label>
        <input
            :id="id"
            :name="name"
            :type="type ?? 'text'"
            :value="model ?? defaultValue"
            :autocomplete="autocomplete"
            :required="required"
            :readonly="readonly"
            :autofocus="autofocus"
            :inputmode="inputmode"
            :placeholder="placeholder"
            :aria-invalid="error ? 'true' : undefined"
            :aria-describedby="error || hint ? `${id}-note` : undefined"
            class="h-9 w-full min-w-0 rounded-md border border-input bg-card px-3 py-1 text-sm shadow-xs transition-[color,box-shadow] outline-none placeholder:text-muted-foreground read-only:bg-muted focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30 aria-invalid:border-destructive aria-invalid:ring-destructive/20"
            @input="model = ($event.target as HTMLInputElement).value"
        />
        <p v-if="error" :id="`${id}-note`" class="text-sm text-destructive">{{ error }}</p>
        <p v-else-if="hint" :id="`${id}-note`" class="text-sm text-muted-foreground">{{ hint }}</p>
    </div>
</template>
