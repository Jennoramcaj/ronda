/** Bytes as KB, MB, GB… with one decimal past KB. */
export function bytes(n: number | null | undefined): string {
    if (n == null) {
        return '—';
    }
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    let i = 0;
    while (n >= 1024 && i < units.length - 1) {
        n /= 1024;
        i++;
    }
    return `${n.toFixed(i < 2 ? 0 : 1)} ${units[i]}`;
}

export const adminTabs = [
    { label: 'Retention', href: '/admin/retention' },
    { label: 'Storage', href: '/admin/storage' },
    { label: 'Users', href: '/admin/users' },
    { label: 'API keys', href: '/admin/api-keys' },
    { label: 'Mail', href: '/admin/mail' },
];
