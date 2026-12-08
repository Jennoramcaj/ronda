<script setup lang="ts">
import { Form, Head, usePage } from '@inertiajs/vue3';

import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import SettingsNav from '@/components/SettingsNav.vue';
import TextField from '@/components/TextField.vue';

const page = usePage();
</script>

<template>
    <Head title="Account" />
    <h1 class="text-xl font-semibold">Settings</h1>
    <SettingsNav />

    <Card title="Profile" description="Changing your email address arrives with email delivery.">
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
