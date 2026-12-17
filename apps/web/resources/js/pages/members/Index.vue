<script setup lang="ts">
import { Form, Head, router, usePage } from '@inertiajs/vue3';
import {
    Copy,
    EllipsisVertical,
    Link2,
    Mail,
    Search,
    Send,
    ShieldAlert,
    ShieldCheck,
    UserMinus,
    UserPlus,
    X,
} from '@lucide/vue';
import { computed, ref, watch } from 'vue';

import Badge from '@/components/Badge.vue';
import Button from '@/components/Button.vue';
import ChoiceCard from '@/components/ChoiceCard.vue';
import ConfirmsPassword from '@/components/ConfirmsPassword.vue';
import Dialog from '@/components/Dialog.vue';
import Dropdown from '@/components/Dropdown.vue';
import EmptyState from '@/components/EmptyState.vue';
import PageHeader from '@/components/PageHeader.vue';
import Segmented from '@/components/Segmented.vue';
import SelectField from '@/components/SelectField.vue';
import TextField from '@/components/TextField.vue';
import { Avatar, AvatarFallback } from '@/components/ui/avatar';
import { DropdownMenuItem, DropdownMenuSeparator } from '@/components/ui/dropdown-menu';
import { roleDescriptions, roleLabel } from '@/lib/alerts';
import { absolute, ago } from '@/lib/time';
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

const props = defineProps<{ members: Member[]; invitations: Invitation[] }>();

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

const tab = ref<'members' | 'invitations'>('members');
const query = ref('');
const inviting = ref(false);
const inviteRole = ref<Role>('member');

const shown = computed(() => {
    const q = query.value.trim().toLowerCase();
    return q ? props.members.filter((m) => `${m.name} ${m.email}`.toLowerCase().includes(q)) : props.members;
});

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
        if (value) tab.value = 'invitations';
    },
    { immediate: true },
);
async function copyLink() {
    if (link.value) {
        await navigator.clipboard.writeText(link.value.url);
        copied.value = true;
    }
}

function initials(name: string) {
    return name
        .split(/\s+/)
        .filter(Boolean)
        .slice(0, 2)
        .map((w) => w[0]!.toUpperCase())
        .join('');
}

function expiry(invitation: Invitation): { text: string; tone: 'gray' | 'amber' | 'red' } {
    const left = new Date(invitation.expires_at).getTime() - Date.now();
    if (left <= 0) return { text: 'Expired', tone: 'red' };
    return { text: `Expires ${ago(invitation.expires_at)}`, tone: left < 24 * 3600 * 1000 ? 'amber' : 'gray' };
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
    if (window.confirm(`Revoke the invitation for ${invitation.email}? Its link stops working.`)) {
        router.delete(`/orgs/${org.value.slug}/invitations/${invitation.id}`, { preserveScroll: true });
    }
}
</script>

<template>
    <Head title="Members" />
    <PageHeader title="Members" :description="`The people in ${org.name}, what they can do, and who is invited.`">
        <Button v-if="canManage" @click="inviting = true"><UserPlus class="size-4" /> Invite</Button>
    </PageHeader>

    <Dialog
        v-model:open="inviting"
        title="Invite someone"
        description="They get an email with a link to join. The link works once, for that address."
        size="lg"
    >
        <Form
            :action="`/orgs/${org.slug}/invitations`"
            method="post"
            reset-on-success
            class="flex flex-col gap-5"
            v-slot="{ errors, processing }"
            @success="inviting = false"
        >
            <TextField
                label="Email"
                name="email"
                type="email"
                placeholder="name@example.com"
                :error="errors.email"
                required
                autofocus
            />
            <fieldset class="flex flex-col gap-2">
                <legend class="mb-2 text-sm font-medium">Role</legend>
                <ChoiceCard
                    v-for="r in invitableRoles"
                    :key="r.value"
                    type="radio"
                    name="role"
                    :value="r.value"
                    :checked="inviteRole === r.value"
                    :title="r.label"
                    :description="roleDescriptions[r.value]"
                    @change="inviteRole = r.value"
                />
                <p v-if="errors.role" class="text-sm text-destructive">{{ errors.role }}</p>
            </fieldset>
            <div class="max-w-48">
                <SelectField
                    label="Link expires in"
                    name="expires_in_days"
                    :options="lifetimes"
                    model-value="7"
                    :error="errors.expires_in_days"
                />
            </div>
            <div class="flex justify-end gap-2 border-t pt-4">
                <Button variant="ghost" @click="inviting = false"><X class="size-4" /> Cancel</Button>
                <Button type="submit" :disabled="processing"><Send class="size-4" /> Send invitation</Button>
            </div>
        </Form>
    </Dialog>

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
                It works once, until {{ absolute(link.expires_at) }}, for the invited email address.
            </p>
            <div class="flex justify-end">
                <Button @click="copyLink"><Copy class="size-4" /> {{ copied ? 'Copied' : 'Copy link' }}</Button>
            </div>
        </div>
    </Dialog>

    <p v-if="page.props.errors?.member" class="text-sm text-destructive">
        {{ page.props.errors.member }}
    </p>

    <div class="flex flex-wrap items-center justify-between gap-3">
        <Segmented
            v-model="tab"
            label="Show"
            :options="[
                { value: 'members', label: 'Members', count: members.length },
                ...(canManage ? [{ value: 'invitations', label: 'Invitations', count: invitations.length }] : []),
            ]"
        />
        <label v-if="tab === 'members'" class="relative">
            <Search
                class="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground"
            />
            <input
                v-model="query"
                type="search"
                aria-label="Search members"
                placeholder="Search by name or email"
                class="h-9 w-64 rounded-md border border-input bg-card pr-3 pl-8 text-sm shadow-xs outline-none placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-ring/30"
            />
        </label>
    </div>

    <ConfirmsPassword v-if="tab === 'members'" v-slot="{ confirm }">
        <ul class="divide-y rounded-xl border bg-card">
            <li v-for="member in shown" :key="member.id" class="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3">
                <Avatar class="size-9">
                    <AvatarFallback class="text-xs font-medium">{{ initials(member.name) }}</AvatarFallback>
                </Avatar>
                <div class="min-w-0 grow basis-48">
                    <p class="flex items-center gap-2 truncate font-medium">
                        {{ member.name }} <Badge v-if="member.id === me.id">you</Badge>
                    </p>
                    <p class="truncate text-sm text-muted-foreground">{{ member.email }}</p>
                </div>
                <span
                    v-if="member.twoFactor"
                    class="flex items-center gap-1 text-xs text-data-ok"
                    title="Two-factor authentication is on"
                    ><ShieldCheck class="size-4" /> 2FA</span
                >
                <span
                    v-else
                    class="flex items-center gap-1 text-xs"
                    :class="member.role === 'member' ? 'text-muted-foreground' : 'text-data-warn'"
                    :title="
                        member.role === 'member'
                            ? 'Two-factor authentication is off'
                            : 'Two-factor authentication is off: recommended for owners and admins'
                    "
                    ><ShieldAlert class="size-4" /> No 2FA</span
                >
                <div class="w-36">
                    <SelectField
                        v-if="isOwner"
                        :model-value="member.role"
                        label="Role"
                        hide-label
                        name="role"
                        :options="roles"
                        @update:model-value="
                            (role) => role && role !== member.role && confirm(() => changeRole(member, role))
                        "
                    />
                    <Badge v-else :tone="member.role === 'member' ? 'gray' : 'indigo'">{{
                        roleLabel(member.role)
                    }}</Badge>
                </div>
                <div class="w-8">
                    <Dropdown v-if="canRemove(member)" align="end">
                        <template #trigger>
                            <Button variant="ghost" size="sm" :aria-label="`More for ${member.name}`"
                                ><EllipsisVertical class="size-4"
                            /></Button>
                        </template>
                        <DropdownMenuItem variant="destructive" @select="confirm(() => remove(member))"
                            ><UserMinus /> Remove from {{ org.name }}</DropdownMenuItem
                        >
                    </Dropdown>
                </div>
            </li>
            <li v-if="!shown.length" class="px-4 py-8 text-center text-sm text-muted-foreground">
                Nobody matches "{{ query }}".
            </li>
        </ul>
    </ConfirmsPassword>

    <template v-else>
        <EmptyState
            v-if="!invitations.length"
            title="No pending invitations"
            description="Invitations wait here until they're accepted or expire."
        >
            <Button @click="inviting = true"><UserPlus class="size-4" /> Invite</Button>
        </EmptyState>
        <ul v-else class="divide-y rounded-xl border bg-card">
            <li
                v-for="invitation in invitations"
                :key="invitation.id"
                class="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3"
            >
                <span
                    class="flex size-9 shrink-0 items-center justify-center rounded-full bg-muted text-muted-foreground"
                >
                    <Mail class="size-4" />
                </span>
                <div class="min-w-0 grow basis-48">
                    <p class="truncate font-medium">{{ invitation.email }}</p>
                    <p class="text-sm text-muted-foreground">
                        Invited as {{ roleLabel(invitation.role).toLowerCase() }}
                    </p>
                </div>
                <Badge :tone="expiry(invitation).tone" :title="absolute(invitation.expires_at)">{{
                    expiry(invitation).text
                }}</Badge>
                <div class="w-8">
                    <Dropdown v-if="canManageInvitation(invitation)" align="end">
                        <template #trigger>
                            <Button variant="ghost" size="sm" :aria-label="`More for ${invitation.email}`"
                                ><EllipsisVertical class="size-4"
                            /></Button>
                        </template>
                        <DropdownMenuItem @select="renew(invitation, 'email')"
                            ><Send /> Send a new email</DropdownMenuItem
                        >
                        <DropdownMenuItem @select="renew(invitation, 'link')"
                            ><Link2 /> Get a new link</DropdownMenuItem
                        >
                        <DropdownMenuSeparator />
                        <DropdownMenuItem variant="destructive" @select="revoke(invitation)"
                            ><X /> Revoke</DropdownMenuItem
                        >
                    </Dropdown>
                </div>
            </li>
        </ul>
        <p class="text-xs text-muted-foreground">A new email or link replaces the previous one, which stops working.</p>
    </template>

    <section class="grid gap-3 sm:grid-cols-3">
        <div v-for="r in roles" :key="r.value" class="rounded-lg border p-3">
            <p class="text-sm font-medium">{{ r.label }}</p>
            <p class="mt-0.5 text-xs text-muted-foreground">{{ roleDescriptions[r.value] }}</p>
        </div>
    </section>
</template>
