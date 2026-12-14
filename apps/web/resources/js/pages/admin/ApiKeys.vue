<script setup lang="ts">
import { Head, router } from '@inertiajs/vue3';

import Badge from '@/components/Badge.vue';
import Button from '@/components/Button.vue';
import DataTable from '@/components/DataTable.vue';
import PageHeader from '@/components/PageHeader.vue';
import type { ApiKey } from '@/types/apiKeys';
import { apiKeyState, permissionLabels } from '@/types/apiKeys';

defineProps<{ keys: ApiKey[] }>();

const now = Date.now();

function revoke(key: ApiKey) {
    if (window.confirm(`Revoke "${key.name}" of ${key.user_email}? Clients using it stop working at once.`)) {
        router.delete(`/admin/api-keys/${key.id}`, { preserveScroll: true });
    }
}
</script>

<template>
    <Head title="API keys" />
    <PageHeader
        title="API keys"
        description="Every personal key of the MCP server on this instance. Revoking one stops it at once."
    />
    <DataTable :columns="['Owner', 'Name', 'Organizations', 'Permission', 'Expires', 'Last used', '']">
        <tr v-for="k in keys" :key="k.id">
            <td class="px-4 py-2">{{ k.user_name }} <span class="text-muted-foreground">{{ k.user_email }}</span></td>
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
            <td colspan="7" class="px-4 py-6 text-center text-muted-foreground">No keys.</td>
        </tr>
    </DataTable>
</template>
