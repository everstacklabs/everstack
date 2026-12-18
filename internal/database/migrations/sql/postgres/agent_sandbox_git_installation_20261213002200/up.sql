ALTER TABLE agent_definitions ADD COLUMN sandbox_git_installation_id bigint
    CHECK (sandbox_git_installation_id >= 0);
