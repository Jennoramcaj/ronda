<script setup lang="ts">
import { router, usePage } from '@inertiajs/vue3';
import { ref, watch } from 'vue';

import Button from './Button.vue';
import Dialog from './Dialog.vue';
import TextField from './TextField.vue';

// Runs a sensitive action, first asking for the password unless it was
// confirmed recently. The server checks again (middleware.RequirePassword).
const page = usePage();
const open = ref(false);
const password = ref('');
const error = ref<string>();
const processing = ref(false);
let pending: (() => void) | undefined;

function confirm(action: () => void) {
    const until = page.props.auth.passwordConfirmedUntil ?? 0;
    if (until - 30_000 > Date.now()) {
        action();
        return;
    }
    pending = action;
    open.value = true;
}

watch(
    () => page.flash.confirmPassword,
    (ask) => {
        if (ask) open.value = true;
    },
);

function submit() {
    processing.value = true;
    router.post(
        '/confirm-password',
        { password: password.value },
        {
            preserveScroll: true,
            preserveState: true,
            onSuccess: () => {
                open.value = false;
                password.value = '';
                error.value = undefined;
                const action = pending;
                pending = undefined;
                action?.();
            },
            onError: (errors) => {
                error.value = errors.password;
            },
            onFinish: () => {
                processing.value = false;
            },
        },
    );
}
</script>

<template>
    <slot :confirm="confirm" />
    <Dialog v-model:open="open" title="Confirm your password" description="This action needs your password again.">
        <form class="flex flex-col gap-4" @submit.prevent="submit">
            <TextField
                v-model="password"
                label="Password"
                name="password"
                type="password"
                autocomplete="current-password"
                :error="error"
                required
                autofocus
            />
            <div class="flex justify-end gap-2">
                <Button variant="secondary" @click="open = false">Cancel</Button>
                <Button type="submit" :disabled="processing">Confirm</Button>
            </div>
        </form>
    </Dialog>
</template>
