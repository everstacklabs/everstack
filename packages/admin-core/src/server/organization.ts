import { createClientFor, createConnectTransport, timestampDate } from '@everstack/client'
import { OrganizationService } from '@everstack/proto/everstack/org/v1/org_service_pb'
import type {
    Organization as ProtoOrganization,
    OrganizationMember as ProtoMember,
    Workspace as ProtoWorkspace,
    OrganizationWithRole as ProtoOrgWithRole,
    MemberRole as ProtoMemberRole,
    WorkspaceEnvironment as ProtoWorkspaceEnv,
} from '@everstack/proto/everstack/org/v1/org_pb'
import type { Timestamp } from '@everstack/client'

/**
 * Organization object
 */
export interface Organization {
    id: string
    slug: string
    name: string
    planTier: string
    billingEmail?: string
    createdAt: Date
    updatedAt: Date
}

/**
 * Organization with the current user's role
 */
export interface OrganizationWithRole {
    organization: Organization
    role: MemberRole
}

/**
 * Member roles
 */
export type MemberRole = 'owner' | 'admin' | 'member' | 'viewer'

/**
 * Organization member
 */
export interface OrganizationMember {
    id: string
    userId: string
    organizationId: string
    role: MemberRole
    joinedAt: Date
    email: string
    name?: string
    avatarUrl?: string
}

/**
 * Workspace environment types
 */
export type WorkspaceEnvironment = 'development' | 'staging' | 'production'

/**
 * Workspace object
 */
export interface Workspace {
    id: string
    organizationId: string
    slug: string
    name: string
    environment: WorkspaceEnvironment
    gatewayUrl: string
    createdAt: Date
    updatedAt: Date
}

/**
 * Create an organization service client
 */
export function createOrganizationClient(baseUrl?: string) {
    const transport = createConnectTransport({
        baseUrl: baseUrl || (typeof window !== 'undefined' ? window.location.origin : ''),
        // Include cookies for session auth
        fetch: (input, init) => fetch(input, { ...init, credentials: 'include' }),
    })
    return createClientFor(OrganizationService)(transport)
}

/**
 * Organization client type
 */
export type OrganizationClient = ReturnType<typeof createOrganizationClient>

// ========== Converters ==========

function protoRoleToRole(protoRole: ProtoMemberRole): MemberRole {
    // Proto enum values: 0=unspecified, 1=owner, 2=admin, 3=member, 4=viewer
    switch (protoRole) {
        case 1: return 'owner'
        case 2: return 'admin'
        case 3: return 'member'
        case 4: return 'viewer'
        default: return 'member'
    }
}

function roleToProtoRole(role: MemberRole): ProtoMemberRole {
    switch (role) {
        case 'owner': return 1 as ProtoMemberRole
        case 'admin': return 2 as ProtoMemberRole
        case 'member': return 3 as ProtoMemberRole
        case 'viewer': return 4 as ProtoMemberRole
        default: return 3 as ProtoMemberRole
    }
}

function protoEnvToEnv(protoEnv: ProtoWorkspaceEnv): WorkspaceEnvironment {
    switch (protoEnv) {
        case 1: return 'development'
        case 2: return 'staging'
        case 3: return 'production'
        default: return 'development'
    }
}

function envToProtoEnv(env: WorkspaceEnvironment): ProtoWorkspaceEnv {
    switch (env) {
        case 'development': return 1 as ProtoWorkspaceEnv
        case 'staging': return 2 as ProtoWorkspaceEnv
        case 'production': return 3 as ProtoWorkspaceEnv
        default: return 1 as ProtoWorkspaceEnv
    }
}

/**
 * Safely convert a proto timestamp to a Date
 * Uses the @bufbuild/protobuf timestampDate helper
 */
function safeTimestampToDate(ts: Timestamp | undefined): Date {
    if (!ts) return new Date()
    return timestampDate(ts)
}

export function protoToOrganization(proto: ProtoOrganization): Organization {
    return {
        id: proto.id,
        slug: proto.slug,
        name: proto.name,
        planTier: proto.planTier,
        billingEmail: proto.billingEmail ?? undefined,
        createdAt: safeTimestampToDate(proto.createdAt),
        updatedAt: safeTimestampToDate(proto.updatedAt),
    }
}

export function protoToOrganizationWithRole(proto: ProtoOrgWithRole): OrganizationWithRole {
    return {
        organization: protoToOrganization(proto.organization!),
        role: protoRoleToRole(proto.role),
    }
}

export function protoToMember(proto: ProtoMember): OrganizationMember {
    return {
        id: proto.id,
        userId: proto.userId,
        organizationId: proto.organizationId,
        role: protoRoleToRole(proto.role),
        joinedAt: safeTimestampToDate(proto.joinedAt),
        email: proto.email,
        name: proto.name ?? undefined,
        avatarUrl: proto.avatarUrl ?? undefined,
    }
}

export function protoToWorkspace(proto: ProtoWorkspace): Workspace {
    return {
        id: proto.id,
        organizationId: proto.organizationId,
        slug: proto.slug,
        name: proto.name,
        environment: protoEnvToEnv(proto.environment),
        gatewayUrl: proto.gatewayUrl,
        createdAt: safeTimestampToDate(proto.createdAt),
        updatedAt: safeTimestampToDate(proto.updatedAt),
    }
}

// ========== Helper Functions ==========

/**
 * Create a new organization
 */
export async function createOrganization(
    client: OrganizationClient,
    name: string,
    slug?: string,
    billingEmail?: string
): Promise<Organization> {
    const response = await client.createOrganization({
        name,
        slug: slug ?? undefined,
        billingEmail: billingEmail ?? undefined,
    })
    return protoToOrganization(response.organization!)
}

/**
 * Get an organization by slug
 */
export async function getOrganizationBySlug(
    client: OrganizationClient,
    slug: string
): Promise<{ organization: Organization; currentUserRole: MemberRole } | null> {
    try {
        const response = await client.getOrganization({
            identifier: {
                case: "slug",
                value: slug,
            }
        })
        if (!response.organization) return null
        return {
            organization: protoToOrganization(response.organization),
            currentUserRole: protoRoleToRole(response.currentUserRole),
        }
    } catch {
        return null
    }
}

/**
 * List all organizations for the current user
 */
export async function listOrganizations(
    client: OrganizationClient
): Promise<OrganizationWithRole[]> {
    const response = await client.listOrganizations({})
    return response.organizations.map(protoToOrganizationWithRole)
}

/**
 * List all members of an organization
 */
export async function listMembers(
    client: OrganizationClient,
    organizationId: string
): Promise<OrganizationMember[]> {
    const response = await client.listMembers({ organizationId })
    return response.members.map(protoToMember)
}

/**
 * List workspaces in an organization
 */
export async function listWorkspaces(
    client: OrganizationClient,
    organizationId: string
): Promise<Workspace[]> {
    const response = await client.listWorkspaces({ organizationId })
    return response.workspaces.map(protoToWorkspace)
}

/**
 * Create a workspace
 */
export async function createWorkspace(
    client: OrganizationClient,
    organizationId: string,
    name: string,
    gatewayUrl: string,
    environment: WorkspaceEnvironment = 'development',
    slug?: string
): Promise<Workspace> {
    const response = await client.createWorkspace({
        organizationId,
        name,
        slug: slug ?? undefined,
        environment: envToProtoEnv(environment),
        gatewayUrl,
    })

    return protoToWorkspace(response.workspace!)
}
