<script setup lang="ts">
import { computed, useId } from 'vue';

import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

// shadcn-vue's Select, styled like the other inputs. It works uncontrolled inside <Form> (a hidden input
// carries the value) or with v-model; `change` fires after the model updates.
defineProps<{
    label: string;
    name: string;
    options: { value: string; label: string }[];
    error?: string;
    hideLabel?: boolean;
}>();

const emit = defineEmits<{ change: [value: string] }>();
const model = defineModel<string>();
const id = useId();

// reka-ui refuses an item whose value is '' (it means "no selection"): the empty option, such as
// "All environments", travels under this value inside the component only.
const EMPTY = '__empty__';
const selected = computed({
    get: () => (model.value ? model.value : EMPTY),
    set: (value: string) => {
        model.value = value === EMPTY ? '' : value;
        emit('change', model.value);
    },
});
</script>

<template>
    <div class="flex flex-col gap-1.5">
        <Label :for="id" :class="{ 'sr-only': hideLabel }">{{ label }}</Label>
        <Select v-model="selected">
            <SelectTrigger :id="id" :aria-invalid="error ? 'true' : undefined" class="w-full bg-card">
                <SelectValue />
            </SelectTrigger>
            <SelectContent>
                <SelectItem
                    v-for="option in options"
                    :key="option.value"
                    :value="option.value === '' ? EMPTY : option.value"
                >
                    {{ option.label }}
                </SelectItem>
            </SelectContent>
        </Select>
        <input type="hidden" :name="name" :value="model ?? ''" />
        <p v-if="error" class="text-sm text-destructive">{{ error }}</p>
    </div>
</template>
