<script setup lang="ts">
import { Label } from 'reka-ui';
import { useId } from 'vue';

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
    <div class="flex flex-col gap-1">
        <Label
            :for="id"
            class="text-sm font-medium text-gray-900 dark:text-gray-100"
            :class="{ 'sr-only': hideLabel }"
            >{{ label }}</Label
        >
        <select
            :id="id"
            v-model="model"
            :name="name"
            :aria-invalid="error ? 'true' : undefined"
            class="rounded-md border border-gray-300 bg-white px-3 py-1.5 text-sm text-gray-900 focus:border-indigo-500 focus:ring-2 focus:ring-indigo-500/30 focus:outline-none dark:border-gray-700 dark:bg-gray-900 dark:text-gray-100"
        >
            <option v-for="option in options" :key="option.value" :value="option.value">{{ option.label }}</option>
        </select>
        <p v-if="error" class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>
    </div>
</template>
