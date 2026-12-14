<script setup lang="ts">
import { Head, router } from '@inertiajs/vue3';
import { computed, reactive, ref } from 'vue';

import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import ConfirmsPassword from '@/components/ConfirmsPassword.vue';
import Dialog from '@/components/Dialog.vue';
import PageHeader from '@/components/PageHeader.vue';
import TextField from '@/components/TextField.vue';
import { bytes } from '@/types/admin';

type Kind = 'spans' | 'events' | 'transactions' | 'logs' | 'check_ins' | 'minute' | 'hour' | 'day';

const props = defineProps<{
    retention: Record<Kind, number> & { updated_by: string | null; updated_at: string | null };
    bounds: Record<Kind, [number, number]>;
    estimate?: Partial<Record<Kind, number>>;
    errors: Partial<Record<Kind, string>>;
}>();

const kinds: { kind: Kind; label: string; hint: string }[] = [
    { kind: 'spans', label: 'Spans', hint: 'The spans of each transaction, for its waterfall.' },
    { kind: 'events', label: 'Events', hint: "Errors and messages, and the apps' session updates." },
    { kind: 'transactions', label: 'Transactions', hint: 'Requests, jobs and commands, and their repeated queries.' },
    { kind: 'logs', label: 'Logs', hint: 'Structured logs.' },
    { kind: 'check_ins', label: 'Check-ins', hint: 'Check-ins of scheduled tasks.' },
    { kind: 'minute', label: 'Per-minute aggregates', hint: 'Charts up to a day, at minute resolution.' },
    { kind: 'hour', label: 'Hourly aggregates', hint: 'At least as long as the per-minute ones.' },
    { kind: 'day', label: 'Daily aggregates', hint: 'At least as long as the hourly ones.' },
];

const values = reactive(
    Object.fromEntries(kinds.map(({ kind }) => [kind, String(props.retention[kind])])) as Record<Kind, string>,
);
const numbers = () => Object.fromEntries(kinds.map(({ kind }) => [kind, Number(values[kind])])) as Record<Kind, number>;
const decreases = computed(() => kinds.filter(({ kind }) => Number(values[kind]) < props.retention[kind]));

const reviewing = ref(false);
function save() {
    if (decreases.value.length === 0) {
        put();
        return;
    }
    router.reload({
        only: ['estimate'],
        data: numbers(),
        onSuccess: () => (reviewing.value = true),
    });
}
function put() {
    reviewing.value = false;
    router.put('/admin/retention', numbers(), { preserveScroll: true });
}
const total = computed(() => Object.values(props.estimate ?? {}).reduce((s, n) => s + (n ?? 0), 0));
</script>

<template>
    <Head title="Retention" />
    <PageHeader
        title="Retention"
        description="How many days the instance keeps each kind of data. Each policy run drops the whole chunks past the limit."
    />
    <Card title="Days to keep">
        <ConfirmsPassword v-slot="{ confirm }">
            <form class="flex max-w-xl flex-col gap-4" @submit.prevent="save">
                <TextField
                    v-for="k in kinds"
                    :key="k.kind"
                    v-model="values[k.kind]"
                    :label="k.label"
                    :name="k.kind"
                    type="number"
                    inputmode="numeric"
                    :hint="`${k.hint} From ${bounds[k.kind][0]} to ${bounds[k.kind][1]} days.`"
                    :error="errors[k.kind]"
                    required
                />
                <p v-if="retention.updated_at" class="text-sm text-muted-foreground">
                    Last changed by {{ retention.updated_by ?? 'a removed user' }} on
                    {{ new Date(retention.updated_at).toLocaleString() }}.
                </p>
                <div><Button type="submit">Save</Button></div>
            </form>
            <Dialog
                v-model:open="reviewing"
                title="Delete older data?"
                description="Shorter retention deletes data at the next run of each policy, within a day. It can't be undone."
            >
                <ul class="mb-2 flex flex-col gap-1 text-sm">
                    <li v-for="k in decreases" :key="k.kind">
                        {{ k.label }}: {{ retention[k.kind] }} → {{ values[k.kind] }} days, about
                        {{ bytes(estimate?.[k.kind] ?? 0) }} deleted
                    </li>
                </ul>
                <p class="mb-4 text-sm text-muted-foreground">
                    About {{ bytes(total) }} in all, from the size of the chunks past the new limits.
                </p>
                <div class="flex justify-end gap-2">
                    <Button variant="secondary" @click="reviewing = false">Cancel</Button>
                    <Button @click="confirm(put)">Delete and save</Button>
                </div>
            </Dialog>
        </ConfirmsPassword>
    </Card>
</template>
