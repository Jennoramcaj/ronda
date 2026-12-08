<script setup lang="ts">
import { Form, Head, Link } from '@inertiajs/vue3';

import Button from '@/components/Button.vue';
import TextField from '@/components/TextField.vue';

defineProps<{ canRegister: boolean }>();
</script>

<template>
    <Head title="Log in" />
    <h1 class="mb-4 text-lg font-semibold">Log in</h1>
    <Form action="/login" method="post" class="flex flex-col gap-4" v-slot="{ errors, processing }">
        <TextField
            label="Email"
            name="email"
            type="email"
            autocomplete="username"
            :error="errors.email"
            required
            autofocus
        />
        <TextField
            label="Password"
            name="password"
            type="password"
            autocomplete="current-password"
            :error="errors.password"
            required
        />
        <Button type="submit" :disabled="processing">Log in</Button>
    </Form>
    <div class="mt-4 flex justify-between text-sm text-gray-600 dark:text-gray-400">
        <Link href="/forgot-password" class="underline">Forgot your password?</Link>
        <Link v-if="canRegister" href="/register" class="underline">Create the first account</Link>
    </div>
</template>
