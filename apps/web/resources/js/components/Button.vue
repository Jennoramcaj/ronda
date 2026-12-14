<script setup lang="ts">
import { Link } from '@inertiajs/vue3';
import { computed } from 'vue';

import { buttonVariants } from '@/components/ui/button';
import { cn } from '@/lib/utils';

const props = withDefaults(
    defineProps<{
        variant?: 'primary' | 'secondary' | 'danger' | 'ghost';
        size?: 'default' | 'sm';
        type?: 'button' | 'submit';
        href?: string;
        disabled?: boolean;
    }>(),
    { variant: 'primary', size: 'default', type: 'button', href: undefined },
);

// Our names for shadcn-vue's variants: primary is the lantern accent.
const classes = computed(() =>
    cn(
        buttonVariants({
            variant: ({ primary: 'default', secondary: 'outline', danger: 'destructive', ghost: 'ghost' } as const)[
                props.variant
            ],
            size: props.size,
        }),
        'cursor-pointer',
    ),
);
</script>

<template>
    <Link v-if="href" :href="href" :class="classes"><slot /></Link>
    <button v-else :type="type" :disabled="disabled" :class="classes"><slot /></button>
</template>
