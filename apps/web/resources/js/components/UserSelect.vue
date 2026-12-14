<script setup lang="ts">
import { Check, ChevronDown } from '@lucide/vue';
import {
    ComboboxAnchor,
    ComboboxContent,
    ComboboxEmpty,
    ComboboxInput,
    ComboboxItem,
    ComboboxPortal,
    ComboboxRoot,
    ComboboxTrigger,
    ComboboxViewport,
} from 'reka-ui';
import { computed, ref } from 'vue';

import { type UserRow, userLabel } from '@/types/performance';

// The user filter: a combobox searched by name, e-mail or id among the users the page loaded.
const props = defineProps<{ users: UserRow[]; modelValue: string }>();
const emit = defineEmits<{ 'update:modelValue': [string] }>();

// reka-ui refuses an empty item value: "All users" is a sentinel, emitted as ''.
const ALL = '\u0000all';
const search = ref('');
const options = computed(() => {
    const list = [...props.users];
    // A user from a link, outside this period's most active ones, stays selectable.
    if (props.modelValue && !list.some((u) => u.id === props.modelValue)) {
        list.push({ id: props.modelValue, name: '', email: '', requests: 0, exceptions: 0, last_seen: '' });
    }
    return list;
});
const filtered = computed(() => {
    const needle = search.value.trim().toLowerCase();
    if (!needle) return options.value;
    return options.value.filter((u) => [u.name, u.email, u.id].some((f) => f?.toLowerCase().includes(needle)));
});
const label = (id: string) => {
    const u = options.value.find((o) => o.id === id);
    return u ? userLabel(u) : '';
};
</script>

<template>
    <ComboboxRoot
        :model-value="modelValue"
        ignore-filter
        open-on-click
        reset-search-term-on-blur
        @update:model-value="emit('update:modelValue', $event === ALL ? '' : (($event as string) ?? ''))"
    >
        <ComboboxAnchor
            class="relative flex h-9 w-60 items-center rounded-md border border-input bg-card shadow-xs focus-within:border-ring focus-within:ring-3 focus-within:ring-ring/30"
        >
            <ComboboxInput
                v-model="search"
                aria-label="User"
                placeholder="All users"
                :display-value="label"
                class="h-full w-full bg-transparent pr-8 pl-3 text-sm outline-none placeholder:text-foreground"
            />
            <ComboboxTrigger class="absolute top-1/2 right-2.5 -translate-y-1/2 text-muted-foreground">
                <ChevronDown class="size-4" />
            </ComboboxTrigger>
        </ComboboxAnchor>
        <ComboboxPortal>
            <ComboboxContent
                position="popper"
                :side-offset="4"
                class="z-50 w-(--reka-combobox-trigger-width) min-w-72 rounded-md border bg-popover p-1 text-popover-foreground shadow-md"
            >
                <ComboboxViewport class="max-h-72 overflow-y-auto">
                    <ComboboxItem
                        :value="ALL"
                        class="flex cursor-pointer items-center gap-2 rounded px-2 py-1.5 text-sm data-highlighted:bg-accent"
                    >
                        <Check class="size-4" :class="modelValue ? 'invisible' : ''" />
                        All users
                    </ComboboxItem>
                    <ComboboxItem
                        v-for="u in filtered"
                        :key="u.id"
                        :value="u.id"
                        class="flex cursor-pointer items-center gap-2 rounded px-2 py-1.5 text-sm data-highlighted:bg-accent"
                    >
                        <Check class="size-4 shrink-0" :class="modelValue === u.id ? '' : 'invisible'" />
                        <span class="min-w-0">
                            <span class="block truncate">{{ u.name || u.email || u.id }}</span>
                            <span v-if="u.name && u.email" class="block truncate text-xs text-muted-foreground">
                                {{ u.email }}
                            </span>
                        </span>
                    </ComboboxItem>
                    <ComboboxEmpty v-if="!filtered.length" class="px-2 py-1.5 text-sm text-muted-foreground">
                        No users match.
                    </ComboboxEmpty>
                </ComboboxViewport>
            </ComboboxContent>
        </ComboboxPortal>
    </ComboboxRoot>
</template>
