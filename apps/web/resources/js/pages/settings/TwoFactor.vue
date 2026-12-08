<script setup lang="ts">
import { Form, Head, router, usePage } from '@inertiajs/vue3';
import { computed } from 'vue';

import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import ConfirmsPassword from '@/components/ConfirmsPassword.vue';
import SettingsNav from '@/components/SettingsNav.vue';
import TextField from '@/components/TextField.vue';

const props = defineProps<{
    enabled: boolean;
    required: boolean;
    setup?: { qr: string; secret: string };
    recoveryCodesLeft?: number;
}>();

const page = usePage();
const recoveryCodes = computed(() => page.flash.recoveryCodes);
const secretGroups = computed(() => props.setup?.secret.match(/.{1,4}/g)?.join(' '));

function regenerate() {
    router.post('/settings/two-factor/recovery-codes', {}, { preserveScroll: true });
}

function disable() {
    router.delete('/settings/two-factor', { preserveScroll: true });
}
</script>

<template>
    <Head title="Two-factor authentication" />
    <h1 class="text-xl font-semibold">Settings</h1>
    <SettingsNav />

    <Card
        title="Two-factor authentication"
        :description="
            enabled
                ? 'On: logging in asks for a code from your authenticator app.'
                : required
                  ? 'Required: you are an owner or admin of an organization.'
                  : 'Off: protect your account with a code from an authenticator app.'
        "
    >
        <div v-if="recoveryCodes?.length" class="mb-6 flex flex-col gap-2">
            <p class="text-sm font-medium">
                Save these recovery codes somewhere safe. Each works once, and they won't be shown again.
            </p>
            <ul class="grid max-w-sm grid-cols-2 gap-1 rounded-md bg-gray-100 p-3 font-mono text-sm dark:bg-gray-800">
                <li v-for="code in recoveryCodes" :key="code">{{ code }}</li>
            </ul>
        </div>

        <div v-if="enabled" class="flex flex-col gap-4">
            <p class="text-sm text-gray-600 dark:text-gray-400">Recovery codes left: {{ recoveryCodesLeft ?? 0 }}</p>
            <ConfirmsPassword v-slot="{ confirm }">
                <div class="flex flex-wrap gap-2">
                    <Button variant="secondary" @click="confirm(regenerate)">New recovery codes</Button>
                    <Button v-if="!required" variant="danger" @click="confirm(disable)">Turn off</Button>
                </div>
            </ConfirmsPassword>
            <p v-if="page.props.errors?.two_factor" class="text-sm text-red-600">{{ page.props.errors.two_factor }}</p>
        </div>

        <div v-else-if="setup" class="flex flex-col gap-4">
            <p class="text-sm">Scan this code with your authenticator app, or enter the key by hand.</p>
            <img
                :src="setup.qr"
                alt="QR code to add Ronda to an authenticator app"
                class="size-48 rounded bg-white p-2"
            />
            <p class="font-mono text-sm break-all select-all">{{ secretGroups }}</p>
            <Form
                action="/settings/two-factor"
                method="put"
                class="flex max-w-xs flex-col gap-4"
                v-slot="{ errors, processing }"
            >
                <TextField
                    label="Code from the app"
                    name="code"
                    inputmode="numeric"
                    autocomplete="one-time-code"
                    :error="errors.code"
                    required
                />
                <div><Button type="submit" :disabled="processing">Turn on</Button></div>
            </Form>
        </div>

        <Form v-else action="/settings/two-factor" method="post" v-slot="{ processing }">
            <Button type="submit" :disabled="processing">Set up two-factor authentication</Button>
        </Form>
    </Card>
</template>
