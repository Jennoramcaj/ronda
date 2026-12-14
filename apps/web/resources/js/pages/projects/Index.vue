<script setup lang="ts">
import { Head, Link, usePage } from '@inertiajs/vue3';
import { Plus } from '@lucide/vue';
import { computed } from 'vue';

import Badge from '@/components/Badge.vue';
import Button from '@/components/Button.vue';
import EmptyState from '@/components/EmptyState.vue';
import PageHeader from '@/components/PageHeader.vue';
import type { ProjectSummary } from '@/types/inertia';

const props = defineProps<{
    projectList: ProjectSummary[];
    canManage: boolean;
    stats?: { project_id: number; unresolved: number; events_24h: number }[];
}>();

const statsOf = computed(() => new Map((props.stats ?? []).map((s) => [s.project_id, s])));

const page = usePage();
const org = page.props.organization!;
</script>

<template>
    <Head title="Projects" />
    <PageHeader title="Projects" description="Each project has its own DSN, issues and performance views.">
        <Button v-if="canManage" :href="`/orgs/${org.slug}/projects/create`"
            ><Plus class="size-4" /> New project</Button
        >
    </PageHeader>

    <ul v-if="projectList.length" class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
        <li v-for="project in projectList" :key="project.id">
            <Link
                :href="`/orgs/${org.slug}/projects/${project.slug}`"
                class="flex h-full flex-col gap-3 rounded-xl border bg-card p-5 transition-colors hover:border-primary/60"
            >
                <span class="flex items-center justify-between gap-2">
                    <span class="truncate text-base font-semibold">{{ project.name }}</span>
                    <Badge>{{ project.platform }}</Badge>
                </span>
                <dl v-if="statsOf.get(project.id)" class="grid grid-cols-2 gap-2">
                    <div>
                        <dt class="text-xs text-muted-foreground">Unresolved issues</dt>
                        <dd class="text-xl font-semibold tabular-nums">
                            {{ statsOf.get(project.id)!.unresolved.toLocaleString('en') }}
                        </dd>
                    </div>
                    <div>
                        <dt class="text-xs text-muted-foreground">Events, last 24 hours</dt>
                        <dd class="text-xl font-semibold tabular-nums">
                            {{ statsOf.get(project.id)!.events_24h.toLocaleString('en') }}
                        </dd>
                    </div>
                </dl>
                <span v-else class="block h-12 animate-pulse rounded bg-muted" />
            </Link>
        </li>
    </ul>
    <EmptyState
        v-else
        title="No projects yet"
        :description="
            canManage
                ? 'Create a project to get its DSN, then send the first event from your app.'
                : 'An admin of this organization can create the first project.'
        "
    >
        <Button v-if="canManage" :href="`/orgs/${org.slug}/projects/create`"
            ><Plus class="size-4" /> New project</Button
        >
    </EmptyState>
</template>
