<script setup lang="ts">
import { Link, usePage } from '@inertiajs/vue3';
import { DropdownMenuLabel, DropdownMenuSeparator } from 'reka-ui';
import { computed } from 'vue';

import Badge from '@/components/Badge.vue';
import Dropdown from '@/components/Dropdown.vue';
import DropdownItem from '@/components/DropdownItem.vue';
import StatusMessage from '@/components/StatusMessage.vue';

// Persistent: app.ts gives every signed-in page this layout, so it survives navigation.
const page = usePage();
const user = computed(() => page.props.auth.user);
const org = computed(() => page.props.organization);
const organizations = computed(() => page.props.organizations ?? []);
const projects = computed(() => page.props.projects ?? []);
</script>

<template>
    <div class="min-h-screen bg-gray-50 text-gray-900 dark:bg-gray-950 dark:text-gray-100">
        <header class="border-b border-gray-200 bg-white dark:border-gray-800 dark:bg-gray-900">
            <div class="mx-auto flex h-14 max-w-6xl items-center justify-between gap-4 px-4">
                <div class="flex items-center gap-3">
                    <Link href="/" class="font-semibold">{{ page.props.name }}</Link>
                    <span v-if="user && organizations.length" class="text-gray-300 dark:text-gray-700">/</span>
                    <Dropdown v-if="user && organizations.length">
                        <template #trigger>
                            <button
                                type="button"
                                class="flex items-center gap-1 rounded-md px-2 py-1 text-sm hover:bg-gray-100 dark:hover:bg-gray-800"
                            >
                                {{ org?.name ?? 'Organizations' }} <span aria-hidden="true">▾</span>
                            </button>
                        </template>
                        <DropdownMenuLabel class="px-2 py-1 text-xs text-gray-500">Organizations</DropdownMenuLabel>
                        <DropdownItem
                            v-for="o in organizations"
                            :key="o.id"
                            :href="`/orgs/${o.slug}`"
                            :active="o.slug === org?.slug"
                        >
                            {{ o.name }} <Badge>{{ o.role }}</Badge>
                        </DropdownItem>
                        <template v-if="user.isAdmin">
                            <DropdownMenuSeparator class="my-1 h-px bg-gray-200 dark:bg-gray-800" />
                            <DropdownItem href="/organizations/create">New organization</DropdownItem>
                        </template>
                    </Dropdown>
                </div>
                <Dropdown v-if="user" align="end">
                    <template #trigger>
                        <button
                            type="button"
                            class="rounded-md px-2 py-1 text-sm hover:bg-gray-100 dark:hover:bg-gray-800"
                        >
                            {{ user.name }} <span aria-hidden="true">▾</span>
                        </button>
                    </template>
                    <DropdownMenuLabel class="px-2 py-1 text-xs text-gray-500">{{ user.email }}</DropdownMenuLabel>
                    <DropdownItem href="/settings">Account settings</DropdownItem>
                    <DropdownItem href="/settings/two-factor">Two-factor authentication</DropdownItem>
                    <DropdownMenuSeparator class="my-1 h-px bg-gray-200 dark:bg-gray-800" />
                    <DropdownItem href="/logout" method="post">Log out</DropdownItem>
                </Dropdown>
            </div>
        </header>
        <div class="mx-auto flex max-w-6xl gap-8 px-4 py-8">
            <nav v-if="org" aria-label="Projects" class="hidden w-48 shrink-0 flex-col gap-1 text-sm md:flex">
                <p class="px-2 pb-1 text-xs font-medium text-gray-500 uppercase">Projects</p>
                <Link
                    v-for="p in projects"
                    :key="p.id"
                    :href="`/orgs/${org.slug}/projects/${p.slug}`"
                    class="truncate rounded-md px-2 py-1.5 hover:bg-gray-100 dark:hover:bg-gray-800"
                    :class="{
                        'bg-gray-100 font-medium dark:bg-gray-800': page.url.startsWith(
                            `/orgs/${org.slug}/projects/${p.slug}`,
                        ),
                    }"
                >
                    {{ p.name }}
                </Link>
                <p v-if="!projects.length" class="px-2 text-gray-500">None yet</p>
                <Link
                    v-if="org.role !== 'member'"
                    :href="`/orgs/${org.slug}/projects/create`"
                    class="rounded-md px-2 py-1.5 text-indigo-600 hover:bg-gray-100 dark:text-indigo-400 dark:hover:bg-gray-800"
                >
                    + New project
                </Link>
                <Link
                    :href="`/orgs/${org.slug}/members`"
                    class="mt-4 rounded-md px-2 py-1.5 text-gray-600 hover:bg-gray-100 dark:text-gray-400 dark:hover:bg-gray-800"
                >
                    Members and settings
                </Link>
            </nav>
            <main class="flex min-w-0 grow flex-col gap-6">
                <StatusMessage />
                <slot />
            </main>
        </div>
        <footer class="mx-auto max-w-6xl px-4 pb-6 text-xs text-gray-500 dark:text-gray-500">
            {{ $page.props.name }} {{ $page.props.version }}
        </footer>
    </div>
</template>
