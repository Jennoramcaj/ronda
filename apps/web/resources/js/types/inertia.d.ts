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
            version?: string;
            status: string | null;
            auth: {
                user: AuthUser | null;
                passwordConfirmedUntil?: number;
            };
            organizations?: OrganizationSummary[];
            /** Instance admins only: mail is only written to the log. */
            mailNeedsSetup?: boolean;
            organization?: OrganizationSummary;
            projects?: ProjectSummary[];
            /** The project of the route, on project pages. */
            currentProject?: ProjectSummary & {
                /** Its unresolved issues, for the navigation. */
                unresolved: number;
            };
        };
        flashDataType: {
            status?: string;
            recoveryCodes?: string[];
            confirmPassword?: boolean;
            invitationLink?: { url: string; expires_at: string; emailed: boolean };
            webhookSecret?: string;
            apiKey?: { name: string; token: string };
        };
    }
}
