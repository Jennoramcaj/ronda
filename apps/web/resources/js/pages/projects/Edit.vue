<script setup lang="ts">
import { Form, Head, Link, router, usePage } from '@inertiajs/vue3';
import { computed, ref } from 'vue';

import Badge from '@/components/Badge.vue';
import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import PageHeader from '@/components/PageHeader.vue';
import ConfirmsPassword from '@/components/ConfirmsPassword.vue';
import DataTable from '@/components/DataTable.vue';
import SetupSnippet from '@/components/SetupSnippet.vue';
import TextField from '@/components/TextField.vue';

interface Key {
    id: number;
    label: string;
    dsn: string;
    revoked_at: string | null;
    created_at: string;
}

const props = defineProps<{
    project: {
        name: string;
        slug: string;
        platform: string;
        allowed_origins: string[];
        errors_per_minute: number;
        transactions_per_minute: number;
        logs_per_minute: number;
        n_plus_one_threshold: number;
    };
    keys: Key[];
    canManage: boolean;
}>();

const page = usePage();
const org = page.props.organization!;
const base = `/orgs/${org.slug}/projects/${props.project.slug}`;
const origins = ref([...props.project.allowed_origins, '']);
const activeKey = computed(() => props.keys.find((k) => !k.revoked_at));

function revoke(key: Key) {
    if (window.confirm(`Revoke "${key.label}"? SDKs using it stop sending events within a minute.`)) {
        router.delete(`${base}/keys/${key.id}`, { preserveScroll: true });
    }
}

function destroy() {
    if (window.confirm(`Delete ${props.project.name} and all its events? This can't be undone.`)) {
        router.delete(base);
    }
}
</script>

<template>
    <Head :title="`${project.name} settings`" />
    <PageHeader
        title="Settings"
        description="DSN keys, rate limits, allowed origins and the N+1 threshold of this project."
    >
        <Button variant="secondary" :href="`${base}/settings/notifications`">Notifications</Button>
        <Button variant="secondary" :href="`${base}/settings/usage`">Usage</Button>
    </PageHeader>

    <Card v-if="canManage" title="Project">
        <Form :action="base" method="put" class="flex max-w-xl flex-col gap-4" v-slot="{ errors, processing }">
            <TextField label="Name" name="name" :default-value="project.name" :error="errors.name" required />
            <TextField
                label="Errors per minute"
                name="errors_per_minute"
                type="number"
                :default-value="project.errors_per_minute"
                hint="Error events past this rate are dropped and counted; SDKs are told to slow down."
                :error="errors.errors_per_minute"
                required
            />
            <TextField
                label="Transactions per minute"
                name="transactions_per_minute"
                type="number"
                :default-value="project.transactions_per_minute"
                hint="The same for transactions, including the segments of streamed spans."
                :error="errors.transactions_per_minute"
                required
            />
            <TextField
                label="Logs per minute"
                name="logs_per_minute"
                type="number"
                :default-value="project.logs_per_minute"
                hint="The same for structured logs, counted one by one."
                :error="errors.logs_per_minute"
                required
            />
            <TextField
                label="N+1 threshold"
                name="n_plus_one_threshold"
                type="number"
                :default-value="project.n_plus_one_threshold"
                hint="A query repeated at least this many times in one request is an N+1 (2 to 100)."
                :error="errors.n_plus_one_threshold"
                required
            />
            <fieldset class="flex flex-col gap-2">
                <legend class="text-sm font-medium">Allowed origins</legend>
                <p class="text-sm text-muted-foreground">
                    Browsers may send events only from these origins, like https://app.example.com. Leave empty for
                    server SDKs: without them a browser can't read ingest's answers, and its SDK counts what it sent as
                    lost.
                </p>
                <input
                    v-for="(_, i) in origins"
                    :key="i"
                    v-model="origins[i]"
                    name="allowed_origins[]"
                    type="url"
                    :aria-label="`Allowed origin ${i + 1}`"
                    placeholder="https://app.example.com"
                    class="h-9 rounded-md border border-input bg-card px-3 py-1 text-sm shadow-xs outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30"
                    @input="i === origins.length - 1 && origins[i] && origins.push('')"
                />
                <p v-if="errors.allowed_origins" class="text-sm text-destructive">
                    {{ errors.allowed_origins }}
                </p>
            </fieldset>
            <div><Button type="submit" :disabled="processing">Save</Button></div>
        </Form>
    </Card>

    <Card title="Keys" description="Each key is a DSN. Revoke a key that leaked: the others keep working.">
        <ConfirmsPassword v-slot="{ confirm }">
            <DataTable :columns="['Label', 'DSN', '']">
                <tr v-for="key in keys" :key="key.id">
                    <td class="px-4 py-2">
                        {{ key.label }}
                        <Badge v-if="key.revoked_at" tone="red" class="ml-1">revoked</Badge>
                    </td>
                    <td
                        class="px-4 py-2 font-mono text-xs break-all select-all"
                        :class="{ 'line-through opacity-60': key.revoked_at }"
                    >
                        {{ key.dsn }}
                    </td>
                    <td class="px-4 py-2 text-right">
                        <Button v-if="canManage && !key.revoked_at" variant="ghost" @click="confirm(() => revoke(key))"
                            >Revoke</Button
                        >
                    </td>
                </tr>
            </DataTable>
        </ConfirmsPassword>
        <Form
            v-if="canManage"
            :action="`${base}/keys`"
            method="post"
            reset-on-success
            class="mt-4 flex max-w-md items-end gap-2"
            v-slot="{ errors, processing }"
        >
            <div class="grow"><TextField label="New key label" name="label" :error="errors.label" required /></div>
            <Button type="submit" variant="secondary" :disabled="processing">Add key</Button>
        </Form>
    </Card>

    <Card v-if="activeKey" title="Setup">
        <SetupSnippet :platform="project.platform" :dsn="activeKey.dsn" />
    </Card>

    <Card
        v-if="canManage"
        title="Delete project"
        description="Revokes every key now; events and issues are deleted in the background."
    >
        <ConfirmsPassword v-slot="{ confirm }">
            <Button variant="danger" @click="confirm(destroy)">Delete {{ project.name }}</Button>
        </ConfirmsPassword>
    </Card>
</template>
