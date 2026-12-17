import {
    AlarmClockOff,
    CircleCheck,
    CircleX,
    Hash,
    Mail,
    MessageCircle,
    RotateCcw,
    Sparkles,
    Webhook,
} from '@lucide/vue';
import type { Component } from 'vue';

// The triggers of a rule, as models.Triggers lists them: issues, then scheduled tasks.
export const triggers: {
    value: string;
    label: string;
    short: string;
    group: 'issues' | 'monitors';
    icon: Component;
}[] = [
    { value: 'new', label: 'A new issue appears', short: 'New issue', group: 'issues', icon: Sparkles },
    { value: 'regressed', label: 'A resolved issue comes back', short: 'Regression', group: 'issues', icon: RotateCcw },
    {
        value: 'monitor_missed',
        label: 'A scheduled task misses a run',
        short: 'Missed run',
        group: 'monitors',
        icon: AlarmClockOff,
    },
    {
        value: 'monitor_failed',
        label: 'A scheduled task fails or times out',
        short: 'Failed task',
        group: 'monitors',
        icon: CircleX,
    },
    {
        value: 'monitor_recovered',
        label: 'A scheduled task recovers',
        short: 'Recovered task',
        group: 'monitors',
        icon: CircleCheck,
    },
];

export const formats: Record<string, { label: string; description: string; hint: string }> = {
    discord: {
        label: 'Discord',
        description: 'A message with the project and a link to each issue.',
        hint: 'In Discord: channel settings → Integrations → Webhooks → Copy Webhook URL.',
    },
    slack: {
        label: 'Slack',
        description: 'A plain-text message in a channel.',
        hint: 'In Slack: an app with Incoming Webhooks, then Add New Webhook to Workspace.',
    },
    generic: {
        label: 'Generic JSON',
        description: 'Signed JSON for your own endpoint or automation.',
        hint: 'Ronda signs each request in the X-Ronda-Signature header.',
    },
};

export const roleDescriptions: Record<string, string> = {
    owner: 'Everything, including roles, other owners and the organization itself.',
    admin: 'Projects, keys, alerts and inviting members.',
    member: 'Sees every project and triages issues.',
};

export function roleLabel(role: string) {
    return role[0].toUpperCase() + role.slice(1);
}

/** "Owners and admins", "Members": who an email channel writes to. */
export function rolesText(roles: string[]) {
    const names = roles.map((r) => `${r}s`);
    const text = names.length > 1 ? `${names.slice(0, -1).join(', ')} and ${names.at(-1)}` : (names[0] ?? 'Nobody');
    return text[0].toUpperCase() + text.slice(1);
}

/** A channel's icon: email, or its webhook's format. */
export function channelIcon(type: string, format?: string): Component {
    if (type === 'email') return Mail;
    return ({ discord: MessageCircle, slack: Hash } as Record<string, Component>)[format ?? ''] ?? Webhook;
}
