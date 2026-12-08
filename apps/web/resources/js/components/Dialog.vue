<script setup lang="ts">
import {
    DialogContent,
    DialogDescription,
    DialogOverlay,
    DialogPortal,
    DialogRoot,
    DialogTitle,
    DialogTrigger,
} from 'reka-ui';

defineProps<{ title: string; description?: string }>();
const open = defineModel<boolean>('open', { default: false });
</script>

<template>
    <DialogRoot v-model:open="open">
        <DialogTrigger v-if="$slots.trigger" as-child><slot name="trigger" /></DialogTrigger>
        <DialogPortal>
            <DialogOverlay class="fixed inset-0 z-40 bg-black/40" />
            <DialogContent
                class="fixed top-1/2 left-1/2 z-50 w-[min(28rem,calc(100vw-2rem))] -translate-x-1/2 -translate-y-1/2 rounded-lg border border-gray-200 bg-white p-6 shadow-lg dark:border-gray-800 dark:bg-gray-900"
            >
                <DialogTitle class="text-base font-semibold text-gray-900 dark:text-gray-100">{{ title }}</DialogTitle>
                <DialogDescription v-if="description" class="mt-1 text-sm text-gray-600 dark:text-gray-400">
                    {{ description }}
                </DialogDescription>
                <div class="mt-4"><slot /></div>
            </DialogContent>
        </DialogPortal>
    </DialogRoot>
</template>
