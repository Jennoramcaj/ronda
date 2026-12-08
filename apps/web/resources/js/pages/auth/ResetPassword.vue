<script setup lang="ts">
import { Form, Head } from '@inertiajs/vue3';

import Button from '@/components/Button.vue';
import TextField from '@/components/TextField.vue';

defineProps<{ token: string; email: string }>();
</script>

<template>
    <Head title="Choose a new password" />
    <h1 class="mb-4 text-lg font-semibold">Choose a new password</h1>
    <Form action="/reset-password" method="post" class="flex flex-col gap-4" v-slot="{ errors, processing }">
        <input type="hidden" name="token" :value="token" />
        <TextField
            label="Email"
            name="email"
            type="email"
            autocomplete="username"
            :default-value="email"
            :error="errors.email"
            readonly
        />
        <TextField
            label="New password"
            name="password"
            type="password"
            autocomplete="new-password"
            hint="At least 12 characters."
            :error="errors.password"
            required
            autofocus
        />
        <TextField
            label="Confirm password"
            name="password_confirmation"
            type="password"
            autocomplete="new-password"
            required
        />
        <Button type="submit" :disabled="processing">Reset password</Button>
    </Form>
</template>
