-- Preserve legacy principals independently of hashes before hash rotation.
-- Retain aliases after key deletion: SSH keys and audit records have their own
-- lifecycle. Aliases grant no authority outside their original tenant.
CREATE TABLE api_key_identity_aliases (
    tenant_id text NOT NULL,
    alias text NOT NULL,
    principal text NOT NULL,
    key_id uuid NOT NULL,
    PRIMARY KEY (tenant_id, alias)
);
CREATE INDEX api_key_identity_aliases_key ON api_key_identity_aliases(key_id);

CREATE FUNCTION capture_api_key_identity(p_id uuid, p_tenant text, p_hash text)
RETURNS void LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    digest text := regexp_replace(p_hash, '^bot:', '');
    stable text := 'apikey:' || p_id::text;
    aliases text[];
BEGIN
    IF p_tenant IS NULL OR p_tenant = '' OR digest IS NULL OR digest = '' THEN
        RETURN;
    END IF;
    aliases := ARRAY['user_' || left(digest, 12), 'apikey:' || digest];
    INSERT INTO api_key_identity_aliases (tenant_id, alias, principal, key_id)
    SELECT p_tenant, value, stable, p_id FROM unnest(aliases) value
    ON CONFLICT (tenant_id, alias) DO NOTHING;
    -- The old 12-character identity can collide. Never choose an arbitrary key
    -- or silently let one key inherit another key's resources.
    IF EXISTS (SELECT 1 FROM api_key_identity_aliases
               WHERE tenant_id=p_tenant AND alias=ANY(aliases) AND key_id<>p_id) THEN
        RAISE EXCEPTION 'API key identity alias collision; migration requires operator review';
    END IF;
END;
$$;

CREATE FUNCTION capture_inserted_api_key_identity() RETURNS trigger
LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    PERFORM capture_api_key_identity(NEW.id, COALESCE(NULLIF(NEW.instance_id,''), NEW.org_id), NEW.hash);
    RETURN NEW;
END;
$$;
CREATE TRIGGER api_key_identity_insert AFTER INSERT OR UPDATE OF org_id, instance_id ON api_keys
FOR EACH ROW EXECUTE FUNCTION capture_inserted_api_key_identity();

-- CREATE TRIGGER holds its api_keys table lock until this transaction commits.
-- Capture only after acquiring that lock: earlier inserts have committed and
-- are visible here; later inserts wait and then execute the installed trigger.
SELECT capture_api_key_identity(id, COALESCE(NULLIF(instance_id,''), org_id), hash)
FROM api_keys;

CREATE FUNCTION canonical_api_key_principal(p_tenant text, p_principal text)
RETURNS text LANGUAGE sql STABLE SET search_path FROM CURRENT AS $$
    SELECT COALESCE((SELECT principal FROM api_key_identity_aliases
                    WHERE tenant_id=p_tenant AND alias=p_principal), p_principal);
$$;
