<script setup lang="ts">
import { Form, Head, usePage } from '@inertiajs/vue3';

import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import SelectField from '@/components/SelectField.vue';
import TextField from '@/components/TextField.vue';

const props = defineProps<{ platforms: string[] }>();

const page = usePage();
const org = page.props.organization!;
const labels: Record<string, string> = {
    laravel: 'Laravel',
    javascript: 'JavaScript (browser)',
    'react-native': 'React Native',
    other: 'Other',
};
const options = props.platforms.map((value) => ({ value, label: labels[value] ?? value }));
</script>

<template>
    <Head title="New project" />
    <Card title="Create a project" :description="`In ${org.name}. You'll get its DSN next.`">
        <Form
            :action="`/orgs/${org.slug}/projects`"
            method="post"
            class="flex max-w-md flex-col gap-4"
            v-slot="{ errors, processing }"
        >
            <TextField label="Name" name="name" :error="errors.name" required autofocus />
            <SelectField
                label="Platform"
                name="platform"
                :options="options"
                model-value="laravel"
                :error="errors.platform"
            />
            <div><Button type="submit" :disabled="processing">Create project</Button></div>
        </Form>
    </Card>
</template>
