<script setup lang="ts">
import { Form, Head, Link } from '@inertiajs/vue3';

import Button from '@/components/Button.vue';
import TextField from '@/components/TextField.vue';

defineProps<{
    token: string;
    organization: string;
    role: string;
    email: string;
    mode: 'accept' | 'wrongAccount' | 'login' | 'register';
}>();
</script>

<template>
    <Head title="Invitation" />
    <h1 class="text-lg font-semibold">Join {{ organization }}</h1>
    <p class="mt-1 mb-4 text-sm text-gray-600 dark:text-gray-400">You're invited as {{ role }}.</p>

    <Form v-if="mode === 'accept'" :action="`/invitations/${token}`" method="post" v-slot="{ processing }">
        <Button type="submit" :disabled="processing">Accept invitation</Button>
    </Form>

    <p v-else-if="mode === 'wrongAccount'" class="text-sm">
        This invitation was sent to another email address. Log out, then open the link again.
    </p>

    <div v-else-if="mode === 'login'" class="flex flex-col gap-3 text-sm">
        <p>{{ email }} already has an account. Log in to accept the invitation.</p>
        <Button href="/login">Log in</Button>
    </div>

    <Form
        v-else
        :action="`/invitations/${token}`"
        method="post"
        class="flex flex-col gap-4"
        v-slot="{ errors, processing }"
    >
        <TextField label="Email" name="email_display" :default-value="email" readonly autocomplete="username" />
        <TextField label="Name" name="name" autocomplete="name" :error="errors.name" required autofocus />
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
        <Button type="submit" :disabled="processing">Create account and join</Button>
    </Form>

    <Link v-if="mode !== 'login'" href="/" class="mt-4 block text-sm text-gray-600 underline dark:text-gray-400"
        >Go to Ronda</Link
    >
</template>
