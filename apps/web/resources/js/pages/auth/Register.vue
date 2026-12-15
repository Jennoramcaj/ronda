<script setup lang="ts">
import { Form, Head } from '@inertiajs/vue3';

import Button from '@/components/Button.vue';
import TextField from '@/components/TextField.vue';

defineProps<{
    token?: string;
    needsToken?: boolean;
}>();
</script>

<template>
    <Head title="Create the first account" />
    <h1 class="text-lg font-semibold">Create the first account</h1>
    <p class="mt-1 mb-4 text-sm text-muted-foreground">
        This account administers the instance. Everyone else joins by invitation.
    </p>
    <p v-if="needsToken" class="text-sm">
        Registration needs the setup link. The web service has written it to its log, in the line "registration is
        open": open that link.
    </p>
    <Form v-else action="/register" method="post" class="flex flex-col gap-4" v-slot="{ errors, processing }">
        <input type="hidden" name="token" :value="token ?? ''" />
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
