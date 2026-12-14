<script setup lang="ts">
import { Form, Head, router, usePage } from '@inertiajs/vue3';
import { computed } from 'vue';

import Badge from '@/components/Badge.vue';
import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import ConfirmsPassword from '@/components/ConfirmsPassword.vue';
import DataTable from '@/components/DataTable.vue';
import PageHeader from '@/components/PageHeader.vue';
import SelectField from '@/components/SelectField.vue';
import TextField from '@/components/TextField.vue';
import type { Role } from '@/types/inertia';

interface Member {
    id: number;
    name: string;
    email: string;
    role: Role;
    twoFactor: boolean;
}

interface Invitation {
    id: number;
    email: string;
    role: Role;
    expires_at: string;
}

defineProps<{ members: Member[]; invitations: Invitation[] }>();

const page = usePage();
const org = computed(() => page.props.organization!);
const me = computed(() => page.props.auth.user!);
const isOwner = computed(() => org.value.role === 'owner');
const canManage = computed(() => org.value.role !== 'member');
const roles: { value: Role; label: string }[] = [
    { value: 'owner', label: 'Owner' },
    { value: 'admin', label: 'Admin' },
    { value: 'member', label: 'Member' },
];
const invitableRoles = computed(() => (isOwner.value ? roles : roles.filter((r) => r.value === 'member')));

function canRemove(member: Member) {
    return member.id !== me.value.id && (isOwner.value || (canManage.value && member.role === 'member'));
}

function changeRole(member: Member, role: string) {
    router.put(`/orgs/${org.value.slug}/members/${member.id}`, { role }, { preserveScroll: true });
}

function remove(member: Member) {
    if (window.confirm(`Remove ${member.name} from ${org.value.name}?`)) {
        router.delete(`/orgs/${org.value.slug}/members/${member.id}`, { preserveScroll: true });
    }
}

function revoke(invitation: Invitation) {
    router.delete(`/orgs/${org.value.slug}/invitations/${invitation.id}`, { preserveScroll: true });
}
</script>

<template>
    <Head title="Members" />
    <PageHeader title="Members" description="People in this organization, their roles, and pending invitations." />

    <Card v-if="page.flash.invitationLink" title="Invitation link">
        <p class="text-sm">We've emailed this link. It's shown only once and works for 72 hours.</p>
        <p class="mt-2 rounded-md bg-muted p-3 font-mono text-sm break-all select-all">
            {{ page.flash.invitationLink }}
        </p>
    </Card>

    <p v-if="page.props.errors?.member" class="text-sm text-destructive">
        {{ page.props.errors.member }}
    </p>

    <ConfirmsPassword v-slot="{ confirm }">
        <DataTable :columns="['Name', 'Email', 'Role', '']">
            <tr v-for="member in members" :key="member.id">
                <td class="px-4 py-2">
                    {{ member.name }}
                    <Badge v-if="member.id === me.id" class="ml-1">you</Badge>
                </td>
                <td class="px-4 py-2 text-muted-foreground">{{ member.email }}</td>
                <td class="px-4 py-2">
                    <SelectField
                        v-if="isOwner"
                        :model-value="member.role"
                        label="Role"
                        hide-label
                        name="role"
                        :options="roles"
                        @update:model-value="(role) => role && confirm(() => changeRole(member, role))"
                    />
                    <Badge v-else :tone="member.role === 'member' ? 'gray' : 'indigo'">{{ member.role }}</Badge>
                    <Badge v-if="member.role !== 'member' && !member.twoFactor" tone="amber" class="ml-1"
                        >2FA pending</Badge
                    >
                </td>
                <td class="px-4 py-2 text-right">
                    <Button v-if="canRemove(member)" variant="ghost" @click="confirm(() => remove(member))"
                        >Remove</Button
                    >
                </td>
            </tr>
        </DataTable>
    </ConfirmsPassword>

    <Card v-if="canManage" title="Invite someone" description="They'll get an email with a link to join.">
        <Form
            :action="`/orgs/${org.slug}/invitations`"
            method="post"
            reset-on-success
            class="flex max-w-xl flex-wrap items-end gap-4"
            v-slot="{ errors, processing }"
        >
            <div class="min-w-64 grow">
                <TextField label="Email" name="email" type="email" :error="errors.email" required />
            </div>
            <SelectField label="Role" name="role" :options="invitableRoles" model-value="member" :error="errors.role" />
            <Button type="submit" :disabled="processing">Invite</Button>
        </Form>
    </Card>

    <Card v-if="canManage && invitations.length" title="Pending invitations">
        <DataTable :columns="['Email', 'Role', 'Expires', '']">
            <tr v-for="invitation in invitations" :key="invitation.id">
                <td class="px-4 py-2">{{ invitation.email }}</td>
                <td class="px-4 py-2"><Badge>{{ invitation.role }}</Badge></td>
                <td class="px-4 py-2 text-muted-foreground">
                    {{ new Date(invitation.expires_at).toLocaleString() }}
                </td>
                <td class="px-4 py-2 text-right">
                    <Button v-if="isOwner || invitation.role === 'member'" variant="ghost" @click="revoke(invitation)"
                        >Revoke</Button
                    >
                </td>
            </tr>
        </DataTable>
    </Card>
</template>
