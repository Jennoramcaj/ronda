export interface ApiKey {
    id: number;
    name: string;
    permission: 'read' | 'read_write';
    all_organizations: boolean;
    organizations: string[];
    expires_at: string;
    last_used_at: string | null;
    last_used_ip: string | null;
    revoked_at: string | null;
    created_at: string;
    user_name: string;
    user_email: string;
}

export const permissionLabels: Record<ApiKey['permission'], string> = {
    read: 'Read only',
    read_write: 'Read and write',
};

export function apiKeyState(k: ApiKey, now: number): 'active' | 'revoked' | 'expired' {
    if (k.revoked_at) return 'revoked';
    return new Date(k.expires_at).getTime() <= now ? 'expired' : 'active';
}
