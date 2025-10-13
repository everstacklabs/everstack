-- Create custom_models table for storing user-configured models from meta-providers

-- Note: model_source enum should already exist in the everstack schema
-- It was created in a previous migration or will be created here
-- Skip if already exists to avoid errors
-- CREATE TYPE everstack.model_source AS ENUM ('manual', 'discovered');

CREATE TABLE IF NOT EXISTS everstack.custom_models (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    provider_name TEXT NOT NULL,
    model_name TEXT NOT NULL,
    display_name TEXT NOT NULL,
    model_metadata JSONB DEFAULT '{}'::jsonb,
    source everstack.model_source NOT NULL DEFAULT 'manual',
    is_active BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    
    -- Ensure unique model per provider
    UNIQUE(provider_name, model_name)
);

-- Create indexes for efficient lookups
CREATE INDEX IF NOT EXISTS idx_custom_models_provider_name 
    ON everstack.custom_models(provider_name);

CREATE INDEX IF NOT EXISTS idx_custom_models_is_active 
    ON everstack.custom_models(is_active);

CREATE INDEX IF NOT EXISTS idx_custom_models_provider_active 
    ON everstack.custom_models(provider_name, is_active);

-- Add foreign key constraint to provider_configurations
-- Constraint may already exist from previous migration attempt, skip if so
-- ALTER TABLE everstack.custom_models
--     ADD CONSTRAINT fk_custom_models_provider
--     FOREIGN KEY (provider_name)
--     REFERENCES everstack.provider_configurations(provider_name)
--     ON DELETE CASCADE;

-- Add comments
COMMENT ON TABLE everstack.custom_models IS 'Stores user-configured custom models from meta-providers (OpenRouter, HuggingFace, Ollama, etc.)';
COMMENT ON COLUMN everstack.custom_models.provider_name IS 'Name of the meta-provider this model belongs to';
COMMENT ON COLUMN everstack.custom_models.model_name IS 'Unique identifier for the model as used in API calls';
COMMENT ON COLUMN everstack.custom_models.display_name IS 'Human-readable name for the model';
COMMENT ON COLUMN everstack.custom_models.model_metadata IS 'JSON metadata: pricing, capabilities, max_tokens, context_length, etc.';
COMMENT ON COLUMN everstack.custom_models.source IS 'How the model was added: manual entry or discovered via API';
COMMENT ON COLUMN everstack.custom_models.is_active IS 'Whether the model is currently active and available for use';

