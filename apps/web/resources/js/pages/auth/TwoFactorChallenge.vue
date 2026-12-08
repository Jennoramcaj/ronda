<script setup lang="ts">
import { Form, Head, Link } from '@inertiajs/vue3';
import { ref } from 'vue';

import Button from '@/components/Button.vue';
import TextField from '@/components/TextField.vue';

const recovery = ref(false);
</script>

<template>
    <Head title="Two-factor authentication" />
    <h1 class="text-lg font-semibold">Two-factor authentication</h1>
    <p class="mt-1 mb-4 text-sm text-gray-600 dark:text-gray-400">
        {{ recovery ? 'Enter one of your recovery codes.' : 'Enter the 6-digit code from your authenticator app.' }}
    </p>
    <Form action="/two-factor-challenge" method="post" class="flex flex-col gap-4" v-slot="{ errors, processing }">
        <TextField
            v-if="recovery"
            label="Recovery code"
            name="recovery_code"
            autocomplete="one-time-code"
            :error="errors.recovery_code ?? errors.code"
            required
            autofocus
        />
        <TextField
            v-else
            label="Code"
            name="code"
            inputmode="numeric"
            autocomplete="one-time-code"
            :error="errors.code"
            required
            autofocus
        />
        <Button type="submit" :disabled="processing">Continue</Button>
    </Form>
    <div class="mt-4 flex justify-between text-sm text-gray-600 dark:text-gray-400">
        <button type="button" class="underline" @click="recovery = !recovery">
            {{ recovery ? 'Use your app instead' : 'Use a recovery code' }}
        </button>
        <Link href="/login" class="underline">Back to log in</Link>
    </div>
</template>
