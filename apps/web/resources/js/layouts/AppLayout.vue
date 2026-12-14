<script setup lang="ts">
import { Link, usePage } from '@inertiajs/vue3';
import { Check, ChevronsUpDown, Database, LogOut, Monitor, Moon, Plus, Settings, ShieldCheck, Sun } from '@lucide/vue';
import { computed } from 'vue';

import BrandMark from '@/components/BrandMark.vue';
import StatusMessage from '@/components/StatusMessage.vue';
import { setTheme, themeChoice } from '@/composables/useTheme';
import { adminTabs } from '@/types/admin';
import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuGroup,
    DropdownMenuItem,
    DropdownMenuLabel,
    DropdownMenuSeparator,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';

// Persistent: app.ts gives every signed-in page this layout, so it survives navigation.
const page = usePage();
const user = computed(() => page.props.auth.user);
const org = computed(() => page.props.organization);
const organizations = computed(() => page.props.organizations ?? []);
const projects = computed(() => page.props.projects ?? []);
const current = computed(() => page.props.currentProject);
const path = computed(() => page.url.split('?')[0]);
const initials = computed(() =>
    (user.value?.name ?? '?')
        .split(/\s+/)
        .map((w) => w[0])
        .join('')
        .slice(0, 2)
        .toUpperCase(),
);

// Environment and period travel with the project tabs, as the views share them.
const shared = computed(() => {
    const query = new URLSearchParams(page.url.split('?')[1] ?? '');
    const keep = new URLSearchParams();
    for (const key of ['environment', 'period']) {
        const v = query.get(key);
        if (v) keep.set(key, v);
    }
    const s = keep.toString();
    return s ? `?${s}` : '';
});

interface Tab {
    label: string;
    href: string;
    active: boolean;
    end?: boolean;
}

const tabs = computed<Tab[]>(() => {
    const o = org.value;
    if (o && current.value) {
        const base = `/orgs/${o.slug}/projects/${current.value.slug}`;
        const t = current.value.tabs;
        const views: [string, string, boolean][] = [
            ['Dashboard', '/dashboard', true],
            ['Issues', '', true],
            ['Releases', '/releases', t.releases],
            ['Requests', '/requests', t.requests],
            ['Jobs', '/jobs', t.jobs],
            ['Commands', '/commands', t.commands],
            ['Scheduler', '/scheduler', t.scheduler],
            ['Queries', '/queries', t.queries],
            ['N+1', '/n-plus-one', t.n_plus_one],
            ['Outgoing HTTP', '/outgoing-http', t.outgoing_http],
            ['Cache', '/cache', t.cache],
            ['Logs', '/logs', t.logs],
            ['Users', '/users', t.requests],
        ];
        const at = (suffix: string) =>
            suffix === ''
                ? path.value === base || path.value.startsWith(`${base}/issues`)
                : path.value.startsWith(base + suffix);
        return [
            ...views
                .filter(([, suffix, shown]) => shown || at(suffix))
                .map(([label, suffix]) => ({ label, href: base + suffix + shared.value, active: at(suffix) })),
            { label: 'Alerts', href: `${base}/alerts`, active: at('/alerts'), end: true },
            { label: 'Settings', href: `${base}/settings`, active: at('/settings'), end: true },
        ];
    }
    if (o) {
        const base = `/orgs/${o.slug}`;
        return [
            {
                label: 'Projects',
                href: `${base}/projects`,
                active: path.value === base || path.value.startsWith(`${base}/projects`),
            },
            { label: 'Members', href: `${base}/members`, active: path.value.startsWith(`${base}/members`) },
            { label: 'Alert channels', href: `${base}/alerts`, active: path.value.startsWith(`${base}/alerts`) },
            { label: 'Settings', href: `${base}/settings`, active: path.value === `${base}/settings` },
        ];
    }
    if (path.value.startsWith('/admin')) {
        return adminTabs.map((t) => ({ ...t, active: path.value.startsWith(t.href) }));
    }
    if (path.value.startsWith('/settings')) {
        return [
            { label: 'Account', href: '/settings', active: path.value === '/settings' },
            {
                label: 'Two-factor authentication',
                href: '/settings/two-factor',
                active: path.value === '/settings/two-factor',
            },
            { label: 'API keys', href: '/settings/api-keys', active: path.value === '/settings/api-keys' },
        ];
    }
    return [];
});
</script>

<template>
    <div class="flex min-h-screen flex-col">
        <header class="sticky top-0 z-30 border-b bg-card/95 backdrop-blur supports-[backdrop-filter]:bg-card/80">
            <div class="mx-auto flex h-14 items-center gap-2 px-4 sm:px-6 lg:px-8">
                <Link href="/" class="mr-2 flex items-center gap-2 font-semibold tracking-tight">
                    <BrandMark />
                    <span>{{ page.props.name }}</span>
                </Link>

                <template v-if="user && organizations.length">
                    <span class="text-muted-foreground/50" aria-hidden="true">/</span>
                    <DropdownMenu>
                        <DropdownMenuTrigger
                            class="flex max-w-56 items-center gap-1.5 rounded-md px-2 py-1.5 text-sm font-medium hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                        >
                            <span class="truncate">{{ org?.name ?? 'Organizations' }}</span>
                            <ChevronsUpDown class="size-3.5 shrink-0 text-muted-foreground" />
                        </DropdownMenuTrigger>
                        <DropdownMenuContent align="start" class="w-64">
                            <DropdownMenuLabel class="text-xs font-normal text-muted-foreground"
                                >Organizations</DropdownMenuLabel
                            >
                            <DropdownMenuItem v-for="o in organizations" :key="o.id" as-child>
                                <Link :href="`/orgs/${o.slug}`" class="flex w-full items-center gap-2">
                                    <span class="flex-1 truncate">{{ o.name }}</span>
                                    <span class="text-xs text-muted-foreground">{{ o.role }}</span>
                                    <Check v-if="o.slug === org?.slug" class="size-4" />
                                </Link>
                            </DropdownMenuItem>
                            <template v-if="user.isAdmin">
                                <DropdownMenuSeparator />
                                <DropdownMenuItem as-child>
                                    <Link href="/organizations/create" class="flex w-full items-center gap-2"
                                        ><Plus class="size-4" /> New organization</Link
                                    >
                                </DropdownMenuItem>
                            </template>
                        </DropdownMenuContent>
                    </DropdownMenu>
                </template>

                <template v-if="org">
                    <span class="text-muted-foreground/50" aria-hidden="true">/</span>
                    <DropdownMenu>
                        <DropdownMenuTrigger
                            class="flex max-w-64 items-center gap-1.5 rounded-md px-2 py-1.5 text-sm font-medium hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                            :class="{ 'text-muted-foreground': !current }"
                        >
                            <span class="truncate">{{ current?.name ?? 'Select a project' }}</span>
                            <ChevronsUpDown class="size-3.5 shrink-0 text-muted-foreground" />
                        </DropdownMenuTrigger>
                        <DropdownMenuContent align="start" class="w-64">
                            <DropdownMenuLabel class="text-xs font-normal text-muted-foreground"
                                >Projects in {{ org.name }}</DropdownMenuLabel
                            >
                            <DropdownMenuItem v-for="p in projects" :key="p.id" as-child>
                                <Link
                                    :href="`/orgs/${org.slug}/projects/${p.slug}`"
                                    class="flex w-full items-center gap-2"
                                >
                                    <span class="flex-1 truncate">{{ p.name }}</span>
                                    <span class="text-xs text-muted-foreground">{{ p.platform }}</span>
                                    <Check v-if="p.slug === current?.slug" class="size-4" />
                                </Link>
                            </DropdownMenuItem>
                            <p v-if="!projects.length" class="px-2 py-1.5 text-sm text-muted-foreground">
                                No projects yet
                            </p>
                            <DropdownMenuSeparator />
                            <DropdownMenuGroup>
                                <DropdownMenuItem as-child>
                                    <Link :href="`/orgs/${org.slug}/projects`" class="w-full">All projects</Link>
                                </DropdownMenuItem>
                                <DropdownMenuItem v-if="org.role !== 'member'" as-child>
                                    <Link
                                        :href="`/orgs/${org.slug}/projects/create`"
                                        class="flex w-full items-center gap-2"
                                        ><Plus class="size-4" /> New project</Link
                                    >
                                </DropdownMenuItem>
                            </DropdownMenuGroup>
                        </DropdownMenuContent>
                    </DropdownMenu>
                </template>

                <div class="flex-1" />

                <DropdownMenu v-if="user">
                    <DropdownMenuTrigger
                        class="flex items-center gap-2 rounded-full p-0.5 pr-2 text-sm hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
                        :aria-label="`Account of ${user.name}`"
                    >
                        <span class="grid size-7 place-items-center rounded-full bg-secondary text-xs font-semibold">{{
                            initials
                        }}</span>
                        <span class="hidden max-w-40 truncate sm:inline">{{ user.name }}</span>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end" class="w-60">
                        <DropdownMenuLabel class="flex flex-col">
                            <span class="truncate">{{ user.name }}</span>
                            <span class="truncate text-xs font-normal text-muted-foreground">{{ user.email }}</span>
                        </DropdownMenuLabel>
                        <DropdownMenuSeparator />
                        <DropdownMenuItem as-child>
                            <Link href="/settings" class="flex w-full items-center gap-2"
                                ><Settings class="size-4" /> Account settings</Link
                            >
                        </DropdownMenuItem>
                        <DropdownMenuItem as-child>
                            <Link href="/settings/two-factor" class="flex w-full items-center gap-2"
                                ><ShieldCheck class="size-4" /> Two-factor authentication</Link
                            >
                        </DropdownMenuItem>
                        <DropdownMenuItem v-if="user.isAdmin" as-child>
                            <Link href="/admin" class="flex w-full items-center gap-2"
                                ><Database class="size-4" /> Instance admin</Link
                            >
                        </DropdownMenuItem>
                        <DropdownMenuSeparator />
                        <DropdownMenuLabel class="text-xs font-normal text-muted-foreground">Theme</DropdownMenuLabel>
                        <DropdownMenuItem
                            v-for="t in [
                                { value: 'light', label: 'Light', icon: Sun },
                                { value: 'dark', label: 'Dark', icon: Moon },
                                { value: 'system', label: 'Same as the system', icon: Monitor },
                            ] as const"
                            :key="t.value"
                            class="flex items-center gap-2"
                            @select="setTheme(t.value)"
                        >
                            <component :is="t.icon" class="size-4" /> <span class="flex-1">{{ t.label }}</span>
                            <Check v-if="themeChoice === t.value" class="size-4" />
                        </DropdownMenuItem>
                        <DropdownMenuSeparator />
                        <DropdownMenuItem as-child>
                            <Link href="/logout" method="post" as="button" class="flex w-full items-center gap-2"
                                ><LogOut class="size-4" /> Log out</Link
                            >
                        </DropdownMenuItem>
                    </DropdownMenuContent>
                </DropdownMenu>
            </div>

            <nav
                v-if="tabs.length"
                aria-label="Sections"
                class="mx-auto flex gap-1 overflow-x-auto overflow-y-hidden px-4 [scrollbar-width:none] sm:px-6 lg:px-8"
            >
                <template v-for="(tab, i) in tabs" :key="tab.href">
                    <div v-if="tab.end && !tabs[i - 1]?.end" class="flex-1" />
                    <Link
                        :href="tab.href"
                        class="relative px-3 pt-1.5 pb-2.5 text-sm whitespace-nowrap transition-colors after:absolute after:inset-x-2 after:bottom-0 after:h-0.5 after:rounded-full"
                        :class="
                            tab.active
                                ? 'font-medium text-foreground after:bg-primary'
                                : 'text-muted-foreground hover:text-foreground after:bg-transparent'
                        "
                        :aria-current="tab.active ? 'page' : undefined"
                        >{{ tab.label }}</Link
                    >
                </template>
            </nav>
        </header>

        <main class="mx-auto flex w-full min-w-0 flex-1 flex-col gap-6 px-4 py-6 sm:px-6 lg:px-8">
            <StatusMessage />
            <slot />
        </main>
        <footer class="mx-auto w-full px-4 pb-6 text-xs text-muted-foreground sm:px-6 lg:px-8">
            {{ $page.props.name }} {{ $page.props.version }}
        </footer>
    </div>
</template>
