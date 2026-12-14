<script setup lang="ts">
import { Form, Head, router, usePage } from '@inertiajs/vue3';
import { computed, ref } from 'vue';

import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import ConfirmsPassword from '@/components/ConfirmsPassword.vue';
import PageHeader from '@/components/PageHeader.vue';
import TextField from '@/components/TextField.vue';

const props = defineProps<{
    alertMutes: { organization_id: number; name: string; muted: boolean }[];
    notifications: { assigned: boolean; status_changed: boolean };
    pendingEmail: { email: string; expires_at: string } | null;
}>();

const page = usePage();
const errors = computed(() => page.props.errors ?? {});
const newEmail = ref('');

function changeEmail() {
    router.put(
        '/settings/email',
        { email: newEmail.value },
        { preserveScroll: true, onSuccess: () => (newEmail.value = '') },
    );
}

function setNotification(key: 'assigned' | 'status_changed', on: boolean) {
    router.put('/settings/notification-settings', { ...props.notifications, [key]: on }, { preserveScroll: true });
}

function mute(organizationId: number, muted: boolean) {
    router.put('/settings/notifications', { organization_id: organizationId, muted }, { preserveScroll: true });
}
</script>

<template>
    <Head title="Account" />
    <PageHeader title="Account" description="Your profile, password, sessions and notifications." />

    <Card title="Profile">
        <Form
            action="/settings/profile"
            method="put"
            class="flex max-w-md flex-col gap-4"
            v-slot="{ errors, processing }"
        >
            <TextField
                label="Name"
                name="name"
                autocomplete="name"
                :default-value="page.props.auth.user?.name"
                :error="errors.name"
                required
            />
            <TextField label="Email" name="email_display" :default-value="page.props.auth.user?.email" readonly />
            <div><Button type="submit" :disabled="processing">Save</Button></div>
        </Form>
    </Card>

    <Card title="Email address" description="We send a link to the new address; the change happens when you open it.">
        <p v-if="pendingEmail" class="mb-4 text-sm">
            Waiting for confirmation from <span class="font-medium">{{ pendingEmail.email }}</span>, until
            {{ new Date(pendingEmail.expires_at).toLocaleTimeString() }}.
        </p>
        <ConfirmsPassword v-slot="{ confirm }">
            <form class="flex max-w-md flex-col gap-4" @submit.prevent="confirm(changeEmail)">
                <TextField
                    v-model="newEmail"
                    label="New email"
                    name="email"
                    type="email"
                    autocomplete="email"
                    :error="errors.email"
                    required
                />
                <div><Button type="submit">Send the link</Button></div>
            </form>
        </ConfirmsPassword>
    </Card>

    <Card
        title="Notifications"
        description="Emails about your issues, and the organizations whose emails you receive. Webhooks are not affected."
    >
        <ul class="mb-4 flex flex-col gap-2 text-sm">
            <li>
                <label class="flex items-center gap-2">
                    <input
                        type="checkbox"
                        :checked="notifications.assigned"
                        @change="setNotification('assigned', !notifications.assigned)"
                        class="size-4 accent-[var(--primary)]"
                    />
                    Email me when an issue is assigned to me
                </label>
            </li>
            <li>
                <label class="flex items-center gap-2">
                    <input
                        type="checkbox"
                        :checked="notifications.status_changed"
                        @change="setNotification('status_changed', !notifications.status_changed)"
                        class="size-4 accent-[var(--primary)]"
                    />
                    Email me when an issue I'm assigned to or I assigned changes status
                </label>
            </li>
        </ul>
        <p class="mb-2 text-sm font-medium">Muting an organization stops all its emails, alerts included.</p>
        <ul class="flex flex-col gap-2 text-sm">
            <li v-for="m in alertMutes" :key="m.organization_id">
                <label class="flex items-center gap-2">
                    <input
                        type="checkbox"
                        :checked="!m.muted"
                        @change="mute(m.organization_id, !m.muted)"
                        class="size-4 accent-[var(--primary)]"
                    />
                    Receive alerts from {{ m.name }}
                </label>
            </li>
            <li v-if="!alertMutes.length" class="text-muted-foreground">You're not in any organization.</li>
        </ul>
    </Card>

    <Card title="Password" description="Changing it logs you out on your other devices.">
        <Form
            action="/settings/password"
            method="put"
            reset-on-success
            class="flex max-w-md flex-col gap-4"
            v-slot="{ errors, processing }"
        >
            <TextField
                label="Current password"
                name="current_password"
                type="password"
                autocomplete="current-password"
                :error="errors.current_password"
                required
            />
            <TextField
                label="New password"
                name="password"
                type="password"
                autocomplete="new-password"
                hint="At least 12 characters."
                :error="errors.password"
                required
            />
            <TextField
                label="Confirm new password"
                name="password_confirmation"
                type="password"
                autocomplete="new-password"
                required
            />
            <div><Button type="submit" :disabled="processing">Change password</Button></div>
        </Form>
    </Card>

    <Card title="Other devices" description="Log out every other browser where you're logged in.">
        <Form
            action="/settings/sessions"
            method="delete"
            reset-on-success
            class="flex max-w-md flex-col gap-4"
            v-slot="{ errors, processing }"
        >
            <TextField
                label="Password"
                name="password"
                type="password"
                autocomplete="current-password"
                :error="errors.password"
                required
            />
            <div><Button type="submit" variant="secondary" :disabled="processing">Log out other devices</Button></div>
        </Form>
    </Card>
</template>
