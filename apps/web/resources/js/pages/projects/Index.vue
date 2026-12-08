<script setup lang="ts">
import { Head, Link, usePage } from '@inertiajs/vue3';

import Badge from '@/components/Badge.vue';
import Button from '@/components/Button.vue';
import Card from '@/components/Card.vue';
import OrganizationNav from '@/components/OrganizationNav.vue';
import type { ProjectSummary } from '@/types/inertia';

defineProps<{ projectList: ProjectSummary[]; canManage: boolean }>();

const page = usePage();
const org = page.props.organization!;
</script>

<template>
    <Head title="Projects" />
    <OrganizationNav />

    <div v-if="canManage" class="flex justify-end">
        <Button :href="`/orgs/${org.slug}/projects/create`">New project</Button>
    </div>

    <ul v-if="projectList.length" class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
        <li v-for="project in projectList" :key="project.id">
            <Link
                :href="`/orgs/${org.slug}/projects/${project.slug}`"
                class="flex items-center justify-between rounded-lg border border-gray-200 bg-white p-4 hover:border-indigo-400 dark:border-gray-800 dark:bg-gray-900"
            >
                <span class="font-medium">{{ project.name }}</span>
                <Badge>{{ project.platform }}</Badge>
            </Link>
        </li>
    </ul>
    <Card v-else title="No projects yet">
        <p class="text-sm text-gray-600 dark:text-gray-400">
            {{
                canManage
                    ? 'Create a project to get its DSN.'
                    : 'An admin of this organization can create the first project.'
            }}
        </p>
    </Card>
</template>
