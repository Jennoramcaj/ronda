<script setup lang="ts">
import { router, usePage } from '@inertiajs/vue3';
import { Mail, Webhook } from '@lucide/vue';
import { computed, reactive, ref } from 'vue';

import Button from '@/components/Button.vue';
import ChoiceCard from '@/components/ChoiceCard.vue';
import TextField from '@/components/TextField.vue';
import { channelIcon, formats as formatInfo, roleDescriptions, roleLabel } from '@/lib/alerts';
import type { AlertChannel } from '@/types/issues';

const props = defineProps<{ channel?: AlertChannel; roles: string[]; formats: string[] }>();
const emit = defineEmits<{ saved: []; cancel: [] }>();

const page = usePage();
const org = page.props.organization!;
const errors = computed(() => page.props.errors ?? {});
const processing = ref(false);

const form = reactive({
    name: props.channel?.name ?? '',
    type: props.channel?.type ?? 'email',
    roles: [...(props.channel?.roles ?? ['owner', 'admin'])],
    url: '',
    format: props.channel?.format || 'discord',
});

function toggleRole(role: string) {
    form.roles = form.roles.includes(role) ? form.roles.filter((r) => r !== role) : [...form.roles, role];
}

function submit() {
    const url = props.channel
        ? `/orgs/${org.slug}/alerts/channels/${props.channel.id}`
        : `/orgs/${org.slug}/alerts/channels`;
    const data =
        form.type === 'email' ? { name: form.name, type: form.type, roles: form.roles } : { ...form, roles: [] };
    router.visit(url, {
        method: props.channel ? 'put' : 'post',
        data,
        preserveScroll: true,
        onStart: () => (processing.value = true),
        onFinish: () => (processing.value = false),
        onSuccess: () => emit('saved'),
    });
}
</script>

<template>
    <form class="flex flex-col gap-6" @submit.prevent="submit">
        <fieldset v-if="!channel" class="flex flex-col gap-2">
            <legend class="mb-2 text-sm font-medium">Type</legend>
            <div class="grid gap-2 sm:grid-cols-2">
                <ChoiceCard
                    type="radio"
                    name="type"
                    :checked="form.type === 'email'"
                    :icon="Mail"
                    title="Email"
                    description="To the members with the roles you choose."
                    @change="form.type = 'email'"
                />
                <ChoiceCard
                    type="radio"
                    name="type"
                    :checked="form.type === 'webhook'"
                    :icon="Webhook"
                    title="Webhook"
                    description="To Discord, Slack or your own endpoint."
                    @change="form.type = 'webhook'"
                />
            </div>
            <p v-if="errors.type" class="text-sm text-destructive">{{ errors.type }}</p>
        </fieldset>

        <TextField
            v-model="form.name"
            label="Name"
            name="name"
            :placeholder="form.type === 'email' ? 'Owners and admins' : 'Discord #alerts'"
            :error="errors.name"
            required
        />

        <fieldset v-if="form.type === 'email'" class="flex flex-col gap-2">
            <legend class="mb-2 text-sm font-medium">Send to members with these roles</legend>
            <div class="grid gap-2">
                <ChoiceCard
                    v-for="role in roles"
                    :key="role"
                    :checked="form.roles.includes(role)"
                    :title="`${roleLabel(role)}s`"
                    :description="roleDescriptions[role]"
                    @change="toggleRole(role)"
                />
            </div>
            <p class="text-xs text-muted-foreground">
                Each person can mute alerts for themselves in their notification settings.
            </p>
            <p v-if="errors.roles" class="text-sm text-destructive">{{ errors.roles }}</p>
        </fieldset>

        <template v-else>
            <fieldset class="flex flex-col gap-2">
                <legend class="mb-2 text-sm font-medium">Format</legend>
                <div class="grid gap-2 sm:grid-cols-3">
                    <ChoiceCard
                        v-for="f in ['discord', 'slack', 'generic'].filter((f) => formats.includes(f))"
                        :key="f"
                        type="radio"
                        name="format"
                        :checked="form.format === f"
                        :title="formatInfo[f]?.label ?? f"
                        :description="formatInfo[f]?.description"
                        :icon="channelIcon('webhook', f)"
                        @change="form.format = f as typeof form.format"
                    />
                </div>
                <p v-if="errors.format" class="text-sm text-destructive">{{ errors.format }}</p>
            </fieldset>
            <TextField
                v-model="form.url"
                label="Webhook URL"
                name="url"
                type="url"
                :placeholder="channel ? `${channel.url} (leave empty to keep it)` : 'https://…'"
                :hint="`${formatInfo[form.format]?.hint ?? ''} Public https addresses only.`"
                :error="errors.url"
                :required="!channel"
            />
        </template>

        <div class="flex justify-end gap-2 border-t pt-4">
            <Button variant="ghost" @click="emit('cancel')">Cancel</Button>
            <Button type="submit" :disabled="processing">{{ channel ? 'Save changes' : 'Create channel' }}</Button>
        </div>
    </form>
</template>
