<script setup lang="ts">
import { Head } from '@inertiajs/vue3';

import Badge from '@/components/Badge.vue';
import DataTable from '@/components/DataTable.vue';
import PageHeader from '@/components/PageHeader.vue';

defineProps<{
    users: {
        id: number;
        name: string;
        email: string;
        is_admin: boolean;
        two_factor: boolean;
        last_login_at: string | null;
        organizations: string[];
    }[];
}>();
</script>

<template>
    <Head title="Users" />
    <PageHeader
        title="Users"
        description="Everyone with an account on this instance. Members are managed in each organization."
    />
    <DataTable :columns="['Name', 'Email', 'Organizations', 'Last login', 'Two-factor']">
        <tr v-for="u in users" :key="u.id">
            <td class="px-4 py-2">{{ u.name }} <Badge v-if="u.is_admin" tone="indigo">admin</Badge></td>
            <td class="px-4 py-2">{{ u.email }}</td>
            <td class="px-4 py-2">{{ u.organizations.join(', ') || '—' }}</td>
            <td class="px-4 py-2 whitespace-nowrap">
                {{ u.last_login_at ? new Date(u.last_login_at).toLocaleString() : 'Never' }}
            </td>
            <td class="px-4 py-2">
                <Badge :tone="u.two_factor ? 'green' : 'gray'">{{ u.two_factor ? 'Yes' : 'No' }}</Badge>
            </td>
        </tr>
    </DataTable>
</template>
