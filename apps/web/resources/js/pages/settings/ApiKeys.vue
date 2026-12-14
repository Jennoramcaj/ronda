<script setup lang="ts">
import { Head, router, usePage } from '@inertiajs/vue3';
import { computed, ref, watch } from 'vue';

import Badge from '@/components/Badge.vue';
import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import ConfirmsPassword from '@/components/ConfirmsPassword.vue';
import DataTable from '@/components/DataTable.vue';
import Dialog from '@/components/Dialog.vue';
import PageHeader from '@/components/PageHeader.vue';
import SelectField from '@/components/SelectField.vue';
import TextField from '@/components/TextField.vue';
import type { ApiKey } from '@/types/apiKeys';
import { apiKeyState, permissionLabels } from '@/types/apiKeys';
import type { OrganizationSummary } from '@/types/inertia';

const props = defineProps<{
    keys: ApiKey[];
    calls: {
        ts: string;
        key_name: string;
        tool: string;
        project: string | null;
        outcome: string;
        duration_ms: number;
    }[];
    organizations: OrganizationSummary[];
    days: number[];
    maxKeys: number;
    mcpUrl: string;
}>();

const page = usePage();
const name = ref('');
const permission = ref('read');
const expires = ref(String(props.days[1] ?? props.days[0]));
const scope = ref<'all' | 'some'>('all');
const chosen = ref<number[]>([]);
const processing = ref(false);

function create() {
    processing.value = true;
    router.post(
        '/settings/api-keys',
        {
            name: name.value,
            permission: permission.value,
            expires_in_days: Number(expires.value),
            organizations: scope.value === 'all' ? [] : chosen.value,
        },
        {
            preserveScroll: true,
            onSuccess: () => {
                if (!page.props.errors?.name) name.value = '';
            },
            onFinish: () => (processing.value = false),
        },
    );
}

function revoke(key: ApiKey) {
    if (window.confirm(`Revoke "${key.name}"? Clients using it stop working at once.`)) {
        router.delete(`/settings/api-keys/${key.id}`, { preserveScroll: true });
    }
}

// A new key is flashed once: the dialog shows it, with the commands that
// connect Claude Code and Codex, until closed, and never again.
const created = computed(() => page.flash.apiKey);
const createdOpen = ref(false);
const copied = ref('');
watch(
    created,
    (value) => {
        createdOpen.value = !!value;
        copied.value = '';
    },
    { immediate: true },
);

const endpoint = computed(() => `${props.mcpUrl.replace(/\/+$/, '')}/mcp`);
const snippets = computed(() => {
    const key = created.value?.token ?? '<key>';
    return [
        {
            id: 'claude',
            title: 'Claude Code',
            text: `claude mcp add --transport http --scope user ronda ${endpoint.value} --header "Authorization: Bearer ${key}"`,
        },
        {
            id: 'mcp-json',
            title: 'Claude Code, .mcp.json in a project (the key stays in RONDA_API_KEY)',
            text: JSON.stringify(
                {
                    mcpServers: {
                        ronda: {
                            type: 'http',
                            url: endpoint.value,
                            headers: { Authorization: 'Bearer ${RONDA_API_KEY}' },
                        },
                    },
                },
                null,
                2,
            ),
        },
        {
            id: 'codex',
            title: 'Codex',
            text: `export RONDA_API_KEY=${key}\ncodex mcp add ronda --url ${endpoint.value} --bearer-token-env-var RONDA_API_KEY`,
        },
        {
            id: 'codex-toml',
            title: 'Codex, ~/.codex/config.toml',
            text: `[mcp_servers.ronda]\nurl = "${endpoint.value}"\nbearer_token_env_var = "RONDA_API_KEY"`,
        },
    ];
});

async function copy(id: string, text: string) {
    await navigator.clipboard.writeText(text);
    copied.value = id;
}

const permissionOptions = Object.entries(permissionLabels).map(([value, label]) => ({ value, label }));
const dayOptions = computed(() => props.days.map((d) => ({ value: String(d), label: `${d} days` })));
const now = Date.now();
const active = computed(() => props.keys.filter((k) => apiKeyState(k, now) === 'active').length);
</script>

<template>
    <Head title="API keys" />
    <PageHeader
        title="API keys"
        description="Personal keys for Claude Code, Codex and other MCP clients: they read errors and performance, and, if you allow it, resolve and assign issues as you."
    />

    <Dialog
        v-model:open="createdOpen"
        title="Your new API key"
        description="Copy it now: it's shown only once. Anyone with it can do what the key allows, as you."
    >
        <div v-if="created" class="flex min-w-0 flex-col gap-4">
            <div class="flex flex-col gap-2">
                <p class="rounded-md bg-muted p-3 font-mono text-sm break-all select-all">{{ created.token }}</p>
                <div class="flex justify-end">
                    <Button size="sm" @click="copy('key', created.token)">
                        {{ copied === 'key' ? 'Copied' : 'Copy key' }}
                    </Button>
                </div>
            </div>
            <div v-for="s in snippets" :key="s.id" class="flex flex-col gap-1">
                <p class="text-sm font-medium">{{ s.title }}</p>
                <pre
                    class="max-h-40 overflow-auto rounded-md bg-muted p-3 font-mono text-xs break-all whitespace-pre-wrap"
                    >{{ s.text }}</pre>
                <div class="flex justify-end">
                    <Button size="sm" variant="secondary" @click="copy(s.id, s.text)">
                        {{ copied === s.id ? 'Copied' : 'Copy' }}
                    </Button>
                </div>
            </div>
        </div>
    </Dialog>

    <Card
        title="New key"
        :description="`It expires: choose how soon. At most ${maxKeys} active keys; you have ${active}.`"
    >
        <ConfirmsPassword v-slot="{ confirm }">
            <form class="grid max-w-xl gap-4" @submit.prevent="confirm(create)">
                <TextField
                    v-model="name"
                    label="Name"
                    name="name"
                    placeholder="Laptop, Claude Code"
                    :error="page.props.errors?.name"
                    required
                />
                <div class="grid gap-4 sm:grid-cols-2">
                    <SelectField
                        v-model="permission"
                        label="Permission"
                        name="permission"
                        :options="permissionOptions"
                    />
                    <SelectField v-model="expires" label="Expires in" name="expires_in_days" :options="dayOptions" />
                </div>
                <fieldset class="flex flex-col gap-2 text-sm">
                    <legend class="mb-1 font-medium">Organizations</legend>
                    <label class="flex items-center gap-2">
                        <input v-model="scope" type="radio" value="all" />
                        All my organizations, also those I join later
                    </label>
                    <label class="flex items-center gap-2">
                        <input v-model="scope" type="radio" value="some" />
                        Only these
                    </label>
                    <div v-if="scope === 'some'" class="ml-6 flex flex-col gap-1">
                        <label v-for="o in organizations" :key="o.id" class="flex items-center gap-2">
                            <input v-model="chosen" type="checkbox" :value="o.id" />
                            {{ o.name }}
                        </label>
                    </div>
                    <p v-if="page.props.errors?.organizations" class="text-destructive">
                        {{ page.props.errors.organizations }}
                    </p>
                </fieldset>
                <p class="text-sm text-muted-foreground">
                    A key never does more than you can: it loses an organization when you leave it, and "Read and write"
                    changes issues only where your role allows it.
                </p>
                <div>
                    <Button type="submit" :disabled="processing || !name">Create key</Button>
                </div>
            </form>
        </ConfirmsPassword>
    </Card>

    <DataTable :columns="['Name', 'Organizations', 'Permission', 'Expires', 'Last used', '']">
        <tr v-for="k in keys" :key="k.id">
            <td class="px-4 py-2">{{ k.name }}</td>
            <td class="px-4 py-2">{{ k.all_organizations ? 'All' : k.organizations.join(', ') || '—' }}</td>
            <td class="px-4 py-2">{{ permissionLabels[k.permission] }}</td>
            <td class="px-4 py-2 whitespace-nowrap">
                <Badge v-if="apiKeyState(k, now) === 'revoked'" tone="gray">Revoked</Badge>
                <Badge v-else-if="apiKeyState(k, now) === 'expired'" tone="gray">Expired</Badge>
                <template v-else>{{ new Date(k.expires_at).toLocaleDateString() }}</template>
            </td>
            <td class="px-4 py-2 whitespace-nowrap">
                <template v-if="k.last_used_at">
                    {{ new Date(k.last_used_at).toLocaleString() }}
                    <span class="text-muted-foreground">{{ k.last_used_ip }}</span>
                </template>
                <template v-else>Never</template>
            </td>
            <td class="px-4 py-2 text-right">
                <Button v-if="apiKeyState(k, now) === 'active'" size="sm" variant="danger" @click="revoke(k)"
                    >Revoke</Button
                >
            </td>
        </tr>
        <tr v-if="!keys.length">
            <td colspan="6" class="px-4 py-6 text-center text-muted-foreground">No keys yet.</td>
        </tr>
    </DataTable>

    <Card title="Activity" description="The last 100 calls made with your keys, kept 30 days.">
        <DataTable :columns="['Time', 'Key', 'Tool', 'Project', 'Outcome', 'Duration']">
            <tr v-for="(c, i) in calls" :key="i">
                <td class="px-4 py-2 whitespace-nowrap">{{ new Date(c.ts).toLocaleString() }}</td>
                <td class="px-4 py-2">{{ c.key_name }}</td>
                <td class="px-4 py-2 font-mono text-xs">{{ c.tool }}</td>
                <td class="px-4 py-2">{{ c.project ?? '—' }}</td>
                <td class="px-4 py-2">
                    <Badge :tone="c.outcome === 'ok' ? 'green' : c.outcome === 'error' ? 'gray' : 'red'">{{
                        c.outcome
                    }}</Badge>
                </td>
                <td class="px-4 py-2 whitespace-nowrap">{{ c.duration_ms }} ms</td>
            </tr>
            <tr v-if="!calls.length">
                <td colspan="6" class="px-4 py-6 text-center text-muted-foreground">No calls yet.</td>
            </tr>
        </DataTable>
    </Card>
</template>
