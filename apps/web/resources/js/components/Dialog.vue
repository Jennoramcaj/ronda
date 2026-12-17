<script setup lang="ts">
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogHeader,
    DialogTitle,
    DialogTrigger,
} from '@/components/ui/dialog';

withDefaults(defineProps<{ title: string; description?: string; size?: 'md' | 'lg' }>(), { size: 'md' });
const open = defineModel<boolean>('open', { default: false });
</script>

<template>
    <Dialog v-model:open="open">
        <DialogTrigger v-if="$slots.trigger" as-child><slot name="trigger" /></DialogTrigger>
        <DialogContent :class="size === 'lg' ? 'max-h-[90vh] overflow-y-auto sm:max-w-2xl' : 'sm:max-w-md'">
            <DialogHeader>
                <DialogTitle>{{ title }}</DialogTitle>
                <DialogDescription v-if="description">{{ description }}</DialogDescription>
            </DialogHeader>
            <slot />
        </DialogContent>
    </Dialog>
</template>
