<script setup lang="ts">
import { router, usePage } from '@inertiajs/vue3';
import { computed, reactive, ref } from 'vue';

import Button from '@/components/Button.vue';
import SelectField from '@/components/SelectField.vue';
import TextField from '@/components/TextField.vue';
import type { AlertChannel } from '@/types/issues';

const props = defineProps<{ channel?: AlertChannel; roles: string[]; formats: string[] }>();
const emit = defineEmits<{ saved: [] }>();

const page = usePage();
const org = page.props.organization!;
const errors = computed(() => page.props.errors ?? {});
const processing = ref(false);

const form = reactive({
    name: props.channel?.name ?? '',
    type: props.channel?.type ?? 'email',
    roles: [...(props.channel?.roles ?? ['owner', 'admin'])],
    url: '',
    format: props.channel?.format || 'slack',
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
    <form class="flex flex-col gap-4" @submit.prevent="submit">
        <TextField v-model="form.name" label="Name" name="name" :error="errors.name" required />
        <SelectField
            v-if="!channel"
            v-model="form.type"
            label="Type"
            name="type"
            :options="[
                { value: 'email', label: 'Email' },
                { value: 'webhook', label: 'Webhook' },
            ]"
            :error="errors.type"
        />
        <fieldset v-if="form.type === 'email'" class="flex flex-col gap-2">
            <legend class="text-sm font-medium">Send to members with these roles</legend>
            <label v-for="role in roles" :key="role" class="flex items-center gap-2 text-sm">
                <input
                    type="checkbox"
                    :checked="form.roles.includes(role)"
                    class="rounded border-gray-300 dark:border-gray-700"
                    @change="toggleRole(role)"
                />
                {{ role }}
            </label>
            <p v-if="errors.roles" class="text-sm text-red-600 dark:text-red-400">{{ errors.roles }}</p>
        </fieldset>
        <template v-else>
            <SelectField
                v-model="form.format"
                label="Format"
                name="format"
                :options="
                    formats.map((f) => ({
                        value: f,
                        label: f === 'generic' ? 'Generic JSON (signed)' : f[0].toUpperCase() + f.slice(1),
                    }))
                "
                :error="errors.format"
            />
            <TextField
                v-model="form.url"
                label="URL"
                name="url"
                type="url"
                :placeholder="channel ? `${channel.url} (leave empty to keep)` : 'https://hooks.example.com/…'"
                hint="Public https addresses only."
                :error="errors.url"
                :required="!channel"
            />
        </template>
        <div><Button type="submit" :disabled="processing">{{ channel ? 'Save' : 'Create channel' }}</Button></div>
    </form>
</template>
