-- Memory collections (always created — backend-agnostic metadata)
CREATE TABLE IF NOT EXISTS everstack.memory_collections (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL,
    name VARCHAR(255) NOT NULL,
    description TEXT,
    embedding_model VARCHAR(255) NOT NULL,
    embedding_dimension INTEGER NOT NULL,
    distance_metric VARCHAR(20) NOT NULL DEFAULT 'cosine',
    metadata JSONB DEFAULT '{}',
    document_count INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(tenant_id, name)
);

-- Memory documents (always created — backend-agnostic)
CREATE TABLE IF NOT EXISTS everstack.memory_documents (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    collection_id UUID NOT NULL REFERENCES everstack.memory_collections(id) ON DELETE CASCADE,
    tenant_id UUID NOT NULL,
    content TEXT NOT NULL,
    metadata JSONB DEFAULT '{}',
    source VARCHAR(255),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Indexes on base tables
CREATE INDEX IF NOT EXISTS idx_memory_collections_tenant ON everstack.memory_collections (tenant_id);
CREATE INDEX IF NOT EXISTS idx_memory_documents_collection ON everstack.memory_documents (collection_id);
CREATE INDEX IF NOT EXISTS idx_memory_documents_tenant ON everstack.memory_documents (tenant_id);

-- Conditionally create pgvector extension and embedding table.
-- If the pgvector extension is not available on this PostgreSQL installation
-- the block is silently skipped; users who rely on an external vector backend
-- (e.g. Qdrant) are unaffected.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'vector') THEN
        CREATE EXTENSION IF NOT EXISTS vector;

        CREATE TABLE IF NOT EXISTS everstack.memory_embeddings (
            id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
            document_id UUID NOT NULL REFERENCES everstack.memory_documents(id) ON DELETE CASCADE,
            collection_id UUID NOT NULL REFERENCES everstack.memory_collections(id) ON DELETE CASCADE,
            chunk_text TEXT NOT NULL,
            chunk_index INTEGER NOT NULL DEFAULT 0,
            embedding vector(3072),
            metadata JSONB DEFAULT '{}',
            created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
        );

        CREATE INDEX IF NOT EXISTS idx_memory_embeddings_collection ON everstack.memory_embeddings (collection_id);
        CREATE INDEX IF NOT EXISTS idx_memory_embeddings_document ON everstack.memory_embeddings (document_id);

        -- ivfflat index requires at least some data to build; CREATE INDEX IF NOT EXISTS
        -- is safe and the index will be used once rows are present.
        CREATE INDEX IF NOT EXISTS idx_memory_embeddings_cosine ON everstack.memory_embeddings
            USING ivfflat (embedding vector_cosine_ops) WITH (lists = 100);

        RAISE NOTICE 'pgvector extension and embedding table created';
    ELSE
        -- Create a plain embeddings table without the vector column.
        -- The pgvector store will fail at runtime but the server starts.
        CREATE TABLE IF NOT EXISTS everstack.memory_embeddings (
            id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
            document_id UUID NOT NULL REFERENCES everstack.memory_documents(id) ON DELETE CASCADE,
            collection_id UUID NOT NULL REFERENCES everstack.memory_collections(id) ON DELETE CASCADE,
            chunk_text TEXT NOT NULL,
            chunk_index INTEGER NOT NULL DEFAULT 0,
            metadata JSONB DEFAULT '{}',
            created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
        );

        CREATE INDEX IF NOT EXISTS idx_memory_embeddings_collection ON everstack.memory_embeddings (collection_id);
        CREATE INDEX IF NOT EXISTS idx_memory_embeddings_document ON everstack.memory_embeddings (document_id);

        RAISE NOTICE 'pgvector not available — embeddings table created without vector column';
    END IF;
END$$;
