<script setup lang="ts">
import { Head, router } from '@inertiajs/vue3';
import { computed, reactive, ref, watch } from 'vue';

import Badge from '@/components/Badge.vue';
import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import ConfirmsPassword from '@/components/ConfirmsPassword.vue';
import PageHeader from '@/components/PageHeader.vue';
import SelectField from '@/components/SelectField.vue';
import TextField from '@/components/TextField.vue';

type Field = { key: string; label: string; hint?: string; secret: boolean; required: boolean; options?: string[] };
type Provider = { name: string; label: string; docs?: string; beta: boolean; fields: Field[] };

const props = defineProps<{
    providers: Provider[];
    settings: {
        provider: string;
        from_address: string;
        from_name: string;
        fields: Record<string, string>;
        secrets_set: Record<string, boolean>;
        unreadable: boolean;
        updated_by: string | null;
        updated_at: string | null;
    };
    env: { mailer: string } | null;
    errors: Record<string, string>;
}>();

const form = reactive({
    provider: props.settings.provider || 'smtp',
    from_address: props.settings.from_address,
    from_name: props.settings.from_name || 'Ronda',
    fields: { ...props.settings.fields } as Record<string, string>,
});
const provider = computed(() => props.providers.find((p) => p.name === form.provider));
// Another provider's values are dropped on save: start its form empty.
watch(
    () => form.provider,
    (name) => (form.fields = name === props.settings.provider ? { ...props.settings.fields } : {}),
);
const saved = (f: Field) => f.secret && form.provider === props.settings.provider && props.settings.secrets_set[f.key];

function save() {
    router.put('/admin/mail', form, { preserveScroll: true });
}
const testing = ref(false);
function test() {
    router.post('/admin/mail/test', {}, { preserveScroll: true, onFinish: () => (testing.value = false) });
    testing.value = true;
}
</script>

<template>
    <Head title="Mail" />
    <PageHeader title="Mail" description="How Ronda sends password resets, invitations, alerts and notifications." />
    <Card v-if="env" title="Set by the environment">
        <div class="flex max-w-xl flex-col gap-4 text-sm">
            <p>
                The <code>MAIL_MAILER</code> variable is <code>{{ env.mailer }}</code>: the environment chooses how mail
                is sent, and it takes precedence over this page, which is read only.
            </p>
            <p class="text-muted-foreground">
                To configure mail here, remove <code>MAIL_MAILER</code> and the other <code>MAIL_</code> variables from
                the environment and restart Ronda.
            </p>
            <div><Button variant="secondary" :disabled="testing" @click="test">Send a test mail</Button></div>
        </div>
    </Card>
    <Card v-else title="Provider">
        <ConfirmsPassword v-slot="{ confirm }">
            <form class="flex max-w-xl flex-col gap-4" @submit.prevent="confirm(save)">
                <p v-if="settings.unreadable" role="alert" class="text-sm text-data-error">
                    The saved settings can't be decrypted (was APP_KEY changed?): enter them again.
                </p>
                <SelectField
                    v-model="form.provider"
                    label="Provider"
                    name="provider"
                    :options="providers.map((p) => ({ value: p.name, label: p.label }))"
                    :error="errors.provider"
                />
                <p v-if="provider && (provider.beta || provider.docs)" class="flex items-center gap-2 text-sm">
                    <Badge v-if="provider.beta" tone="amber">Beta</Badge>
                    <a
                        v-if="provider.docs"
                        :href="provider.docs"
                        target="_blank"
                        rel="noopener noreferrer"
                        class="underline underline-offset-4"
                    >
                        {{ provider.label }} documentation
                    </a>
                </p>
                <template v-if="provider?.name !== 'none'">
                    <TextField
                        v-model="form.from_address"
                        label="From address"
                        name="from_address"
                        type="email"
                        hint="An address of a domain verified with the provider."
                        :error="errors.from_address"
                        required
                    />
                    <TextField v-model="form.from_name" label="From name" name="from_name" :error="errors.from_name" />
                </template>
                <template v-for="f in provider?.fields ?? []" :key="`${form.provider}.${f.key}`">
                    <SelectField
                        v-if="f.options"
                        v-model="form.fields[f.key]"
                        :label="f.label"
                        :name="`fields.${f.key}`"
                        :options="f.options.map((o) => ({ value: o, label: o }))"
                        :error="errors[`fields.${f.key}`]"
                    />
                    <TextField
                        v-else
                        v-model="form.fields[f.key]"
                        :label="f.label"
                        :name="`fields.${f.key}`"
                        :type="f.secret ? 'password' : 'text'"
                        autocomplete="off"
                        :hint="saved(f) ? 'Saved — leave empty to keep it.' : f.hint"
                        :error="errors[`fields.${f.key}`]"
                        :required="f.required && !saved(f)"
                    />
                </template>
                <p v-if="settings.updated_at" class="text-sm text-muted-foreground">
                    Last changed by {{ settings.updated_by ?? 'a removed user' }} on
                    {{ new Date(settings.updated_at).toLocaleString() }}.
                </p>
                <div class="flex gap-2">
                    <Button type="submit">Save</Button>
                    <Button type="button" variant="secondary" :disabled="testing" @click="test"
                        >Send a test mail</Button
                    >
                </div>
            </form>
        </ConfirmsPassword>
    </Card>
</template>
