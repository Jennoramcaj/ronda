<script setup lang="ts">
import { DropdownMenu, DropdownMenuContent, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';

withDefaults(defineProps<{ align?: 'start' | 'end' }>(), { align: 'start' });
</script>

<template>
    <DropdownMenu>
        <DropdownMenuTrigger as-child><slot name="trigger" /></DropdownMenuTrigger>
        <DropdownMenuContent :align="align" class="min-w-48"><slot /></DropdownMenuContent>
    </DropdownMenu>
</template>
