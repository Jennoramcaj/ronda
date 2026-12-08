<script setup lang="ts">
import { Form, Head } from '@inertiajs/vue3';

import Button from '@/components/Button.vue';
import TextField from '@/components/TextField.vue';
</script>

<template>
    <Head title="Confirm your password" />
    <h1 class="text-lg font-semibold">Confirm your password</h1>
    <p class="mt-1 mb-4 text-sm text-gray-600 dark:text-gray-400">This page needs your password again.</p>
    <Form action="/confirm-password" method="post" class="flex flex-col gap-4" v-slot="{ errors, processing }">
        <TextField
            label="Password"
            name="password"
            type="password"
            autocomplete="current-password"
            :error="errors.password"
            required
            autofocus
        />
        <Button type="submit" :disabled="processing">Confirm</Button>
    </Form>
</template>
