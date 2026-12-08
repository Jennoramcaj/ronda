<script setup lang="ts">
import { Head } from '@inertiajs/vue3';

import Card from '@/components/Card.vue';
</script>

<template>
    <Head title="Welcome" />
    <Card title="You're not in an organization yet">
        <p class="text-sm text-gray-600 dark:text-gray-400">Ask an owner or admin of an organization to invite you.</p>
    </Card>
</template>
