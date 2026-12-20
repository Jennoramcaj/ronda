<script setup lang="ts">
import { Link, usePage } from '@inertiajs/vue3';
import {
    Archive,
    Bell,
    BriefcaseBusiness,
    Check,
    ChevronsUpDown,
    CircleAlert,
    Clock,
    Database,
    FolderKanban,
    Globe,
    HardDrive,
    KeyRound,
    LayoutDashboard,
    LogOut,
    Mail,
    Monitor,
    Moon,
    Plus,
    Repeat,
    ScrollText,
    Send,
    Settings,
    ShieldCheck,
    Sun,
    Tag,
    Terminal,
    UserRound,
    Users,
    Zap,
} from '@lucide/vue';
import { type Component, computed, ref, watch } from 'vue';

import BrandMark from '@/components/BrandMark.vue';
import StatusMessage from '@/components/StatusMessage.vue';
import { rememberPage } from '@/composables/useBack';
import { keptFilters, rememberFilters } from '@/composables/useRange';
import { setTheme, themeChoice } from '@/composables/useTheme';
import { adminTabs } from '@/types/admin';
import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuLabel,
    DropdownMenuSeparator,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Separator } from '@/components/ui/separator';
import {
    Sidebar,
    SidebarContent,
    SidebarFooter,
    SidebarGroup,
    SidebarGroupContent,
    SidebarGroupLabel,
    SidebarHeader,
    SidebarInset,
    SidebarMenu,
    SidebarMenuBadge,
    SidebarMenuButton,
    SidebarMenuItem,
    SidebarProvider,
    SidebarRail,
    SidebarTrigger,
} from '@/components/ui/sidebar';

// Persistent: app.ts gives every signed-in page this layout, so it survives navigation. The sidebar
// collapses to its icons (the trigger, or Cmd/Ctrl+B) and remembers it in a cookie; on phones it's a sheet.
const page = usePage();
const user = computed(() => page.props.auth.user);
const org = computed(() => page.props.organization);
const organizations = computed(() => page.props.organizations ?? []);
const projects = computed(() => page.props.projects ?? []);
const current = computed(() => page.props.currentProject);
const path = computed(() => page.url.split('?')[0]);
const initials = (name: string | undefined) =>
    (name ?? '?')
        .split(/\s+/)
        .map((w) => w[0])
        .join('')
        .slice(0, 2)
        .toUpperCase();

// Environment, period and a range chosen on a chart travel with the project's sections: the last ones a
// page showed, also through pages whose URL doesn't carry them (composables/useRange).
watch(
    () => page.url,
    (url) => rememberFilters(url, page.props.range !== undefined),
    { immediate: true },
);
const shared = computed(() => keptFilters());

const lastSection = ref('');

interface Item {
    label: string;
    href: string;
    icon: Component;
    active: boolean;
    badge?: number;
}
interface Group {
    label?: string;
    items: Item[];
}

const nav = computed<{ groups: Group[]; end: Item[] }>(() => {
    const o = org.value;
    const p = current.value;
    if (o && p) {
        const base = `/orgs/${o.slug}/projects/${p.slug}`;
        const at = (suffix: string) =>
            suffix === ''
                ? path.value === base || path.value.startsWith(`${base}/issues`)
                : path.value.startsWith(base + suffix);
        // A trace opened from a section is that section's detail: the section stays lit.
        const onTrace = path.value.startsWith(`${base}/traces/`);
        // Every view, with or without data: an empty one says so on its page.
        const views = (list: [string, string, Component][]) =>
            list.map(([label, suffix, icon]) => ({
                label,
                icon,
                href: base + suffix + shared.value,
                active: at(suffix) || (onTrace && lastSection.value === label),
            }));
        return {
            groups: [
                {
                    items: [
                        ...views([['Dashboard', '/dashboard', LayoutDashboard]]),
                        { ...views([['Issues', '', CircleAlert]])[0], badge: p.unresolved },
                    ],
                },
                {
                    label: 'Activity',
                    items: views([
                        ['Requests', '/requests', Globe],
                        ['Jobs', '/jobs', BriefcaseBusiness],
                        ['Commands', '/commands', Terminal],
                        ['Scheduler', '/scheduler', Clock],
                        ['Queries', '/queries', Database],
                        ['N+1', '/n-plus-one', Repeat],
                        ['Outgoing HTTP', '/outgoing-http', Send],
                        ['Cache', '/cache', HardDrive],
                    ]),
                },
                {
                    label: 'Monitoring',
                    items: views([
                        ['Users', '/users', Users],
                        ['Logs', '/logs', ScrollText],
                        ['Releases', '/releases', Tag],
                    ]),
                },
            ],
            end: [
                { label: 'Alerts', href: `${base}/alerts`, icon: Bell, active: at('/alerts') },
                { label: 'Settings', href: `${base}/settings`, icon: Settings, active: at('/settings') },
            ],
        };
    }
    if (o) {
        const base = `/orgs/${o.slug}`;
        return {
            groups: [
                {
                    label: o.name,
                    items: [
                        {
                            label: 'Projects',
                            href: `${base}/projects`,
                            icon: FolderKanban,
                            active: path.value === base || path.value.startsWith(`${base}/projects`),
                        },
                        {
                            label: 'Members',
                            href: `${base}/members`,
                            icon: Users,
                            active: path.value.startsWith(`${base}/members`),
                        },
                        {
                            label: 'Alert channels',
                            href: `${base}/alerts`,
                            icon: Bell,
                            active: path.value.startsWith(`${base}/alerts`),
                        },
                    ],
                },
            ],
            end: [
                {
                    label: 'Settings',
                    href: `${base}/settings`,
                    icon: Settings,
                    active: path.value === `${base}/settings`,
                },
            ],
        };
    }
    if (path.value.startsWith('/admin')) {
        const icons: Component[] = [Archive, HardDrive, Users, KeyRound, Mail];
        return {
            groups: [
                {
                    label: 'Instance admin',
                    items: adminTabs.map((t, i) => ({ ...t, icon: icons[i], active: path.value.startsWith(t.href) })),
                },
            ],
            end: [],
        };
    }
    if (path.value.startsWith('/settings')) {
        return {
            groups: [
                {
                    label: 'Your account',
                    items: [
                        { label: 'Account', href: '/settings', icon: UserRound, active: path.value === '/settings' },
                        {
                            label: 'Two-factor authentication',
                            href: '/settings/two-factor',
                            icon: ShieldCheck,
                            active: path.value === '/settings/two-factor',
                        },
                        {
                            label: 'API keys',
                            href: '/settings/api-keys',
                            icon: KeyRound,
                            active: path.value === '/settings/api-keys',
                        },
                    ],
                },
            ],
            end: [],
        };
    }
    return { groups: [], end: [] };
});

const section = computed(() => [...nav.value.groups.flatMap((g) => g.items), ...nav.value.end].find((i) => i.active));
watch(
    section,
    (s) => {
        if (s) lastSection.value = s.label;
    },
    { immediate: true },
);
// Every project page but a trace is where a trace goes back to.
watch(
    () => page.url,
    (url) => {
        if (current.value && section.value && !path.value.includes('/traces/')) {
            rememberPage(url, current.value.slug, section.value.label);
        }
    },
    { immediate: true },
);

const navButton =
    'text-sidebar-foreground data-[active=true]:bg-primary/12 data-[active=true]:text-foreground data-[active=true]:ring-1 data-[active=true]:ring-primary/35 data-[active=true]:[&>svg]:text-primary';
</script>

<template>
    <SidebarProvider>
        <Sidebar collapsible="icon">
            <SidebarHeader>
                <SidebarMenu>
                    <SidebarMenuItem>
                        <DropdownMenu v-if="user && organizations.length">
                            <DropdownMenuTrigger as-child>
                                <SidebarMenuButton
                                    size="lg"
                                    class="data-[state=open]:bg-sidebar-accent"
                                    :tooltip="current?.name ?? org?.name ?? 'Organizations'"
                                >
                                    <span
                                        class="grid size-8 shrink-0 place-items-center rounded-md bg-primary text-sm font-semibold text-primary-foreground"
                                        >{{ initials(current?.name ?? org?.name ?? page.props.name) }}</span
                                    >
                                    <span class="grid min-w-0 flex-1 leading-tight">
                                        <span class="truncate font-semibold text-foreground">{{
                                            current?.name ?? org?.name ?? 'Organizations'
                                        }}</span>
                                        <span class="truncate text-xs text-muted-foreground">{{
                                            current ? org?.name : org ? 'Organization' : 'Choose one'
                                        }}</span>
                                    </span>
                                    <ChevronsUpDown class="ml-auto size-4 text-muted-foreground" />
                                </SidebarMenuButton>
                            </DropdownMenuTrigger>
                            <DropdownMenuContent align="start" side="bottom" class="w-64">
                                <template v-if="org">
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
                                    <DropdownMenuSeparator />
                                </template>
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
                                <DropdownMenuItem v-if="user.isAdmin" as-child>
                                    <Link href="/organizations/create" class="flex w-full items-center gap-2"
                                        ><Plus class="size-4" /> New organization</Link
                                    >
                                </DropdownMenuItem>
                            </DropdownMenuContent>
                        </DropdownMenu>
                        <SidebarMenuButton v-else size="lg" as-child>
                            <Link href="/" class="font-semibold">
                                <BrandMark />
                                <span>{{ page.props.name }}</span>
                            </Link>
                        </SidebarMenuButton>
                    </SidebarMenuItem>
                </SidebarMenu>
            </SidebarHeader>

            <SidebarContent>
                <nav aria-label="Sections" class="contents">
                    <SidebarGroup v-for="(group, i) in nav.groups" :key="group.label ?? i">
                        <SidebarGroupLabel v-if="group.label">{{ group.label }}</SidebarGroupLabel>
                        <SidebarGroupContent>
                            <SidebarMenu>
                                <SidebarMenuItem v-for="item in group.items" :key="item.href">
                                    <SidebarMenuButton
                                        as-child
                                        :is-active="item.active"
                                        :tooltip="item.label"
                                        :class="navButton"
                                    >
                                        <Link :href="item.href" :aria-current="item.active ? 'page' : undefined">
                                            <component :is="item.icon" />
                                            <span>{{ item.label }}</span>
                                        </Link>
                                    </SidebarMenuButton>
                                    <SidebarMenuBadge
                                        v-if="item.badge"
                                        class="rounded-md bg-data-error/15 font-mono text-data-error"
                                        :aria-label="`${item.badge} unresolved`"
                                        >{{ item.badge > 999 ? '999+' : item.badge }}</SidebarMenuBadge
                                    >
                                </SidebarMenuItem>
                            </SidebarMenu>
                        </SidebarGroupContent>
                    </SidebarGroup>

                    <SidebarGroup v-if="nav.end.length" class="mt-auto">
                        <SidebarGroupContent>
                            <SidebarMenu>
                                <SidebarMenuItem v-for="item in nav.end" :key="item.href">
                                    <SidebarMenuButton
                                        as-child
                                        :is-active="item.active"
                                        :tooltip="item.label"
                                        :class="navButton"
                                    >
                                        <Link :href="item.href" :aria-current="item.active ? 'page' : undefined">
                                            <component :is="item.icon" />
                                            <span>{{ item.label }}</span>
                                        </Link>
                                    </SidebarMenuButton>
                                </SidebarMenuItem>
                            </SidebarMenu>
                        </SidebarGroupContent>
                    </SidebarGroup>
                </nav>
            </SidebarContent>

            <SidebarFooter v-if="user">
                <SidebarMenu>
                    <SidebarMenuItem>
                        <DropdownMenu>
                            <DropdownMenuTrigger as-child>
                                <SidebarMenuButton
                                    size="lg"
                                    class="data-[state=open]:bg-sidebar-accent"
                                    :aria-label="`Account of ${user.name}`"
                                >
                                    <span
                                        class="grid size-8 shrink-0 place-items-center rounded-md border bg-sidebar-accent text-xs font-semibold text-foreground"
                                        >{{ initials(user.name) }}</span
                                    >
                                    <span class="grid min-w-0 flex-1 leading-tight">
                                        <span class="truncate font-medium text-foreground">{{ user.name }}</span>
                                        <span class="truncate text-xs text-muted-foreground">{{ user.email }}</span>
                                    </span>
                                    <ChevronsUpDown class="ml-auto size-4 text-muted-foreground" />
                                </SidebarMenuButton>
                            </DropdownMenuTrigger>
                            <DropdownMenuContent align="end" side="right" class="w-60">
                                <DropdownMenuLabel class="flex flex-col">
                                    <span class="truncate">{{ user.name }}</span>
                                    <span class="truncate text-xs font-normal text-muted-foreground">{{
                                        user.email
                                    }}</span>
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
                                        ><Zap class="size-4" /> Instance admin</Link
                                    >
                                </DropdownMenuItem>
                                <DropdownMenuSeparator />
                                <DropdownMenuLabel class="text-xs font-normal text-muted-foreground"
                                    >Theme</DropdownMenuLabel
                                >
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
                                    <Link
                                        href="/logout"
                                        method="post"
                                        as="button"
                                        class="flex w-full items-center gap-2"
                                        ><LogOut class="size-4" /> Log out</Link
                                    >
                                </DropdownMenuItem>
                            </DropdownMenuContent>
                        </DropdownMenu>
                    </SidebarMenuItem>
                </SidebarMenu>
            </SidebarFooter>
            <SidebarRail />
        </Sidebar>

        <SidebarInset class="min-w-0">
            <header
                class="sticky top-0 z-20 flex h-14 shrink-0 items-center gap-2 border-b bg-background/90 px-4 backdrop-blur supports-[backdrop-filter]:bg-background/75"
            >
                <SidebarTrigger class="-ml-1 text-muted-foreground" />
                <Separator orientation="vertical" class="mx-1 data-[orientation=vertical]:h-4" />
                <p class="flex min-w-0 items-center gap-1.5 text-sm">
                    <span v-if="current" class="truncate text-muted-foreground">{{ current.name }}</span>
                    <span v-if="current && section" class="text-muted-foreground/50" aria-hidden="true">/</span>
                    <span v-if="section || !current" class="truncate font-medium">{{
                        section?.label ?? page.props.name
                    }}</span>
                    <template v-if="current && path.includes('/traces/')">
                        <span class="text-muted-foreground/50" aria-hidden="true">/</span>
                        <span class="truncate font-medium">Trace</span>
                    </template>
                </p>
                <!-- A page's filters (ViewFilters) teleport here, at the top right, as the views share them. -->
                <div id="page-filters" class="ml-auto flex min-w-0 items-center gap-2" />
            </header>

            <div class="flex w-full min-w-0 flex-1 flex-col gap-6 px-4 py-6 sm:px-6 lg:px-8">
                <p
                    v-if="$page.props.mailNeedsSetup"
                    role="status"
                    class="flex items-center gap-2 rounded-lg border border-data-warn/30 bg-data-warn/10 px-3 py-2 text-sm"
                >
                    <Mail class="size-4 shrink-0 text-data-warn" />
                    <span>
                        Mail isn't configured: password resets and invitations are only written to the log.
                        <Link href="/admin/mail" class="font-medium underline underline-offset-4">Configure mail</Link>
                    </span>
                </p>
                <StatusMessage />
                <slot />
            </div>
            <footer class="w-full px-4 pb-6 text-xs text-muted-foreground sm:px-6 lg:px-8">
                {{ $page.props.name }} {{ $page.props.version }}
            </footer>
        </SidebarInset>
    </SidebarProvider>
</template>
