import '@inertiajs/core';

export type Role = 'owner' | 'admin' | 'member';

export interface AuthUser {
    id: number;
    name: string;
    email: string;
    isAdmin: boolean;
    twoFactor: boolean;
}

export interface OrganizationSummary {
    id: number;
    name: string;
    slug: string;
    role: Role;
}

export interface ProjectSummary {
    id: number;
    name: string;
    slug: string;
    platform: string;
}

declare module '@inertiajs/core' {
    export interface InertiaConfig {
        sharedPageProps: {
            name: string;
            version: string;
            status: string | null;
            auth: {
                user: AuthUser | null;
                passwordConfirmedUntil?: number;
            };
            organizations?: OrganizationSummary[];
            organization?: OrganizationSummary;
            projects?: ProjectSummary[];
        };
        flashDataType: {
            status?: string;
            recoveryCodes?: string[];
            confirmPassword?: boolean;
            invitationLink?: string;
            webhookSecret?: string;
        };
    }
}
