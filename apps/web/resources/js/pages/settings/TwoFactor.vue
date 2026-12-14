<script setup lang="ts">
import { Head, router, usePage } from '@inertiajs/vue3';
import { computed, ref } from 'vue';

import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import ConfirmsPassword from '@/components/ConfirmsPassword.vue';
import PageHeader from '@/components/PageHeader.vue';
import TextField from '@/components/TextField.vue';

const props = defineProps<{
    enabled: boolean;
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

function start() {
    router.post('/settings/two-factor', {}, { preserveScroll: true });
}

// Turning two-factor on needs the password, as turning it off: the server
// checks it too (middleware.RequirePassword).
const code = ref('');
function turnOn() {
    router.put('/settings/two-factor', { code: code.value }, { preserveScroll: true });
}
</script>

<template>
    <Head title="Two-factor authentication" />
    <PageHeader
        title="Two-factor authentication"
        description="A code from an authenticator app, on top of your password."
    />

    <Card
        title="Two-factor authentication"
        :description="
            enabled
                ? 'On: logging in asks for a code from your authenticator app.'
                : 'Off: protect your account with a code from an authenticator app.'
        "
    >
        <div v-if="recoveryCodes?.length" class="mb-6 flex flex-col gap-2">
            <p class="text-sm font-medium">
                Save these recovery codes somewhere safe. Each works once, and they won't be shown again.
            </p>
            <ul class="grid max-w-sm grid-cols-2 gap-1 rounded-md bg-muted p-3 font-mono text-sm">
                <li v-for="code in recoveryCodes" :key="code">{{ code }}</li>
            </ul>
        </div>

        <div v-if="enabled" class="flex flex-col gap-4">
            <p class="text-sm text-muted-foreground">Recovery codes left: {{ recoveryCodesLeft ?? 0 }}</p>
            <ConfirmsPassword v-slot="{ confirm }">
                <div class="flex flex-wrap gap-2">
                    <Button variant="secondary" @click="confirm(regenerate)">New recovery codes</Button>
                    <Button variant="danger" @click="confirm(disable)">Turn off</Button>
                </div>
            </ConfirmsPassword>
            <p v-if="page.props.errors?.two_factor" class="text-sm text-destructive">
                {{ page.props.errors.two_factor }}
            </p>
        </div>

        <ConfirmsPassword v-else-if="setup" v-slot="{ confirm }">
            <div class="flex flex-col gap-4">
                <p class="text-sm">Scan this code with your authenticator app, or enter the key by hand.</p>
                <img
                    :src="setup.qr"
                    alt="QR code to add Ronda to an authenticator app"
                    class="size-48 rounded bg-white p-2"
                />
                <p class="font-mono text-sm break-all select-all">{{ secretGroups }}</p>
                <form class="flex max-w-xs flex-col gap-4" @submit.prevent="confirm(turnOn)">
                    <TextField
                        v-model="code"
                        label="Code from the app"
                        name="code"
                        inputmode="numeric"
                        autocomplete="one-time-code"
                        :error="page.props.errors?.code"
                        required
                    />
                    <div><Button type="submit">Turn on</Button></div>
                </form>
            </div>
        </ConfirmsPassword>

        <ConfirmsPassword v-else v-slot="{ confirm }">
            <Button @click="confirm(start)">Set up two-factor authentication</Button>
        </ConfirmsPassword>
    </Card>
</template>
