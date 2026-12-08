<script setup lang="ts">
import { absolute, ago } from '@/lib/time';

defineProps<{ at: string }>();
</script>

<template>
    <time :datetime="at" :title="absolute(at)">{{ ago(at) }}</time>
</template>
