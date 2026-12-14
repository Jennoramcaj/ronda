<script setup lang="ts">
import { Form, Head, router, usePage } from '@inertiajs/vue3';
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
const lifetimes = [
    { value: '1', label: '1 day' },
    { value: '3', label: '3 days' },
    { value: '7', label: '7 days' },
    { value: '14', label: '14 days' },
];

// A link is flashed once, after an invitation or a "Copy link": the dialog
// shows it until closed, and never again.
const link = computed(() => page.flash.invitationLink);
const linkOpen = ref(false);
const copied = ref(false);
watch(
    link,
    (value) => {
        linkOpen.value = !!value;
        copied.value = false;
    },
    { immediate: true },
);
async function copyLink() {
    if (link.value) {
        await navigator.clipboard.writeText(link.value.url);
        copied.value = true;
    }
}

function canManageInvitation(invitation: Invitation) {
    return isOwner.value || (canManage.value && invitation.role === 'member');
}

function renew(invitation: Invitation, delivery: 'email' | 'link') {
    router.post(`/orgs/${org.value.slug}/invitations/${invitation.id}/token`, { delivery }, { preserveScroll: true });
}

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

    <Dialog
        v-model:open="linkOpen"
        title="Invitation link"
        :description="
            link?.emailed
                ? 'We\'ve emailed this link. It\'s shown only once.'
                : 'A new link: the previous one no longer works. It\'s shown only once.'
        "
    >
        <div v-if="link" class="flex flex-col gap-3">
            <p class="rounded-md bg-muted p-3 font-mono text-sm break-all select-all">{{ link.url }}</p>
            <p class="text-sm text-muted-foreground">
                It works once, until {{ new Date(link.expires_at).toLocaleString() }}, for the invited email address.
            </p>
            <div class="flex justify-end">
                <Button @click="copyLink">{{ copied ? 'Copied' : 'Copy link' }}</Button>
            </div>
        </div>
    </Dialog>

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
            <SelectField
                label="Expires in"
                name="expires_in_days"
                :options="lifetimes"
                model-value="7"
                :error="errors.expires_in_days"
            />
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
                <td class="px-4 py-2 text-right whitespace-nowrap">
                    <template v-if="canManageInvitation(invitation)">
                        <Button variant="ghost" size="sm" @click="renew(invitation, 'email')">Resend email</Button>
                        <Button variant="ghost" size="sm" @click="renew(invitation, 'link')">Copy link</Button>
                        <Button variant="ghost" size="sm" @click="revoke(invitation)">Revoke</Button>
                    </template>
                </td>
            </tr>
        </DataTable>
    </Card>
</template>
