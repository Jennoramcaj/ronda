<script setup lang="ts">
import { Form, Head, router, usePage } from '@inertiajs/vue3';

import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import PageHeader from '@/components/PageHeader.vue';
import TextField from '@/components/TextField.vue';

defineProps<{ canUpdate: boolean }>();

const page = usePage();
const org = page.props.organization!;

function leave() {
    if (window.confirm(`Leave ${org.name}?`)) {
        router.delete(`/orgs/${org.slug}/membership`);
    }
}
</script>

<template>
    <Head title="Organization settings" />
    <PageHeader title="Organization settings" description="Name and identity of this organization." />

    <Card v-if="canUpdate" title="Name">
        <Form
            :action="`/orgs/${org.slug}`"
            method="put"
            class="flex max-w-md flex-col gap-4"
            v-slot="{ errors, processing }"
        >
            <TextField label="Name" name="name" :default-value="org.name" :error="errors.name" required />
            <div><Button type="submit" :disabled="processing">Save</Button></div>
        </Form>
    </Card>

    <Card title="Leave organization" description="You'll lose access to its projects until someone invites you again.">
        <Button variant="danger" @click="leave">Leave {{ org.name }}</Button>
        <p v-if="page.props.errors?.member" class="mt-2 text-sm text-destructive">
            {{ page.props.errors.member }}
        </p>
    </Card>
</template>
