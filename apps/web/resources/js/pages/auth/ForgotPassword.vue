<script setup lang="ts">
import { Form, Head, Link } from '@inertiajs/vue3';

import Button from '@/components/Button.vue';
import TextField from '@/components/TextField.vue';
</script>

<template>
    <Head title="Forgot your password?" />
    <h1 class="text-lg font-semibold">Forgot your password?</h1>
    <p class="mt-1 mb-4 text-sm text-gray-600 dark:text-gray-400">We'll email you a link to choose a new one.</p>
    <Form action="/forgot-password" method="post" class="flex flex-col gap-4" v-slot="{ errors, processing }">
        <TextField
            label="Email"
            name="email"
            type="email"
            autocomplete="username"
            :error="errors.email"
            required
            autofocus
        />
        <Button type="submit" :disabled="processing">Send reset link</Button>
    </Form>
    <Link href="/login" class="mt-4 block text-sm text-gray-600 underline dark:text-gray-400">Back to log in</Link>
</template>
