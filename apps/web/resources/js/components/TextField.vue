<script setup lang="ts">
import { Label } from 'reka-ui';
import { useId } from 'vue';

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
    <div class="flex flex-col gap-1">
        <Label :for="id" class="text-sm font-medium text-gray-900 dark:text-gray-100">{{ label }}</Label>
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
            class="rounded-md border border-gray-300 bg-white px-3 py-1.5 text-sm text-gray-900 shadow-xs focus:border-indigo-500 focus:outline-none focus:ring-2 focus:ring-indigo-500/30 read-only:bg-gray-50 dark:border-gray-700 dark:bg-gray-900 dark:text-gray-100 dark:read-only:bg-gray-800"
            :class="{ 'border-red-500 dark:border-red-500': error }"
            @input="model = ($event.target as HTMLInputElement).value"
        />
        <p v-if="error" :id="`${id}-note`" class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>
        <p v-else-if="hint" :id="`${id}-note`" class="text-sm text-gray-500 dark:text-gray-400">{{ hint }}</p>
    </div>
</template>
