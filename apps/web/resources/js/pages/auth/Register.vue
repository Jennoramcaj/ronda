<script setup lang="ts">
import { Form, Head } from '@inertiajs/vue3';

import Button from '@/components/Button.vue';
import TextField from '@/components/TextField.vue';
</script>

<template>
    <Head title="Create the first account" />
    <h1 class="text-lg font-semibold">Create the first account</h1>
    <p class="mt-1 mb-4 text-sm text-gray-600 dark:text-gray-400">
        This account administers the instance. Everyone else joins by invitation.
    </p>
    <Form action="/register" method="post" class="flex flex-col gap-4" v-slot="{ errors, processing }">
        <TextField label="Name" name="name" autocomplete="name" :error="errors.name" required autofocus />
        <TextField label="Email" name="email" type="email" autocomplete="username" :error="errors.email" required />
        <TextField
            label="Password"
            name="password"
            type="password"
            autocomplete="new-password"
            hint="At least 12 characters."
            :error="errors.password"
            required
        />
        <TextField
            label="Confirm password"
            name="password_confirmation"
            type="password"
            autocomplete="new-password"
            required
        />
        <Button type="submit" :disabled="processing">Create account</Button>
    </Form>
</template>
