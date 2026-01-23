-- Rollback self-hosted authentication tables
-- WARNING: This will delete all user data!

DROP TABLE IF EXISTS everstack.auth_config;
DROP TABLE IF EXISTS everstack.magic_link_tokens;
DROP TABLE IF EXISTS everstack.invitations;
DROP TABLE IF EXISTS everstack.user_credentials;
DROP TABLE IF EXISTS everstack.organization_members;
DROP TABLE IF EXISTS everstack.organizations;
DROP TABLE IF EXISTS everstack.sessions;
DROP TABLE IF EXISTS everstack.users;
