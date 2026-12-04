-- Public model metrics v2: provider spans keyed by endpoint, with error
-- origin. See docs/design/public-model-uptime.md.
--
-- model_metrics_hourly summed every provider span, including calls tenants
-- pointed at their own base URLs (httpbin, webhook catchers, aggregators,
-- loopback addresses), and counted every failure against the provider. A
-- SummingMergeTree cannot have that traffic taken back out, so v2 is a new
-- table fed by a new view. v1 and its view stay as they are: the previous
-- gateway image reads v1, so a rollback needs nothing from this migration.
--
-- endpoint is part of the key ('official', 'custom', or '' for a span the
-- gateway did not stamp) and the public service reads 'official' only, so a
-- provenance mistake can be corrected without rebuilding the table.
--
-- The view reads only what the gateway stamped
-- (internal/providers/tracing/error_origin.go): it adds no parsing to the
-- trace insert path. The one-off seed below classifies older, unstamped
-- spans from their URL, status and message instead.

CREATE TABLE IF NOT EXISTS model_metrics_hourly_v2 (
    tenant_id String CODEC(ZSTD(1)),
    period DateTime CODEC(Delta(4), ZSTD(1)),
    provider LowCardinality(String) CODEC(ZSTD(1)),
    endpoint LowCardinality(String) CODEC(ZSTD(1)),
    publisher LowCardinality(String) CODEC(ZSTD(1)),
    canonical_model_id String CODEC(ZSTD(1)),
    model String CODEC(ZSTD(1)),

    request_count UInt64,
    error_count UInt64,
    provider_error_count UInt64,
    caller_error_count UInt64,
    input_tokens UInt64,
    output_tokens UInt64,
    reasoning_tokens UInt64,
    cache_read_tokens UInt64,
    cache_write_tokens UInt64,
    total_cost_usd Float64,

    latency_total_ms Float64,
    latency_samples UInt64,
    ttft_total_ms Float64,
    ttft_samples UInt64,
    stream_output_tokens UInt64,
    generation_duration_ms Float64,

    INDEX idx_provider provider TYPE set(0) GRANULARITY 4,
    INDEX idx_publisher publisher TYPE set(0) GRANULARITY 4,
    INDEX idx_canonical_model canonical_model_id TYPE bloom_filter(0.01) GRANULARITY 4
) ENGINE = SummingMergeTree()
PARTITION BY toYYYYMM(period)
ORDER BY (period, provider, endpoint, publisher, canonical_model_id, tenant_id, model)
SETTINGS index_granularity = 8192;

CREATE MATERIALIZED VIEW IF NOT EXISTS mv_model_metrics_hourly_v2
TO model_metrics_hourly_v2 AS
WITH
    lowerUTF8(SpanAttributes['provider']) AS serving_provider,
    coalesce(
        nullIf(SpanAttributes['model.served'], ''),
        nullIf(SpanAttributes['llm.response.model'], ''),
        nullIf(SpanAttributes['model.requested'], ''),
        nullIf(SpanAttributes['llm.request.model'], ''),
        ''
    ) AS served_model,
    lowerUTF8(SpanAttributes['model.publisher']) AS stamped_publisher,
    if(stamped_publisher != '', stamped_publisher, serving_provider) AS model_publisher,
    lowerUTF8(SpanAttributes['model.canonical_id']) AS stamped_canonical,
    if(
        stamped_canonical != '',
        stamped_canonical,
        concat(model_publisher, '/', lowerUTF8(served_model))
    ) AS canonical_id,
    lower(StatusCode) IN ('error', 'status_code_error') AS failed,
    SpanAttributes['model_metrics.endpoint'] AS endpoint,
    if(failed, SpanAttributes['model_metrics.error_origin'], '') AS error_origin,
    greatest(coalesce(
        nullIf(toInt64OrZero(SpanAttributes['llm.tokens.input']), 0),
        nullIf(toInt64OrZero(SpanAttributes['gen_ai.usage.input_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['gen_ai.usage.prompt_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['response.prompt_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['prompt_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['input_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['input_token_count']), 0),
        nullIf(toInt64OrZero(SpanAttributes['llm.token_count.prompt']), 0),
        nullIf(toInt64OrZero(SpanAttributes['llm.usage.prompt_tokens']), 0),
        0
    ), 0) AS input_count,
    greatest(coalesce(
        nullIf(toInt64OrZero(SpanAttributes['llm.tokens.output']), 0),
        nullIf(toInt64OrZero(SpanAttributes['gen_ai.usage.output_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['gen_ai.usage.completion_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['response.completion_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['completion_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['output_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['output_token_count']), 0),
        nullIf(toInt64OrZero(SpanAttributes['llm.token_count.completion']), 0),
        nullIf(toInt64OrZero(SpanAttributes['llm.usage.completion_tokens']), 0),
        0
    ), 0) AS output_count,
    greatest(coalesce(
        nullIf(toInt64OrZero(SpanAttributes['llm.tokens.reasoning']), 0),
        nullIf(toInt64OrZero(SpanAttributes['gen_ai.usage.reasoning_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['reasoning_tokens']), 0),
        0
    ), 0) AS reasoning_count,
    greatest(coalesce(
        nullIf(toInt64OrZero(SpanAttributes['llm.tokens.cache_read']), 0),
        nullIf(toInt64OrZero(SpanAttributes['llm.tokens.cached']), 0),
        nullIf(toInt64OrZero(SpanAttributes['gen_ai.usage.cache_read_input_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['cache_read_tokens']), 0),
        0
    ), 0) AS cache_read_count,
    greatest(coalesce(
        nullIf(toInt64OrZero(SpanAttributes['llm.tokens.cache_write']), 0),
        nullIf(toInt64OrZero(SpanAttributes['gen_ai.usage.cache_creation_input_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['cache_write_tokens']), 0),
        0
    ), 0) AS cache_write_count,
    greatest(toFloat64OrZero(SpanAttributes['llm.stream.time_to_first_token_ms']), 0) AS ttft_ms,
    greatest(toFloat64OrZero(SpanAttributes['llm.stream.total_latency_ms']), 0) AS stream_latency_ms
SELECT
    SpanAttributes['tenant.id'] AS tenant_id,
    toStartOfHour(Timestamp) AS period,
    serving_provider AS provider,
    endpoint,
    model_publisher AS publisher,
    canonical_id AS canonical_model_id,
    served_model AS model,
    toUInt64(1) AS request_count,
    toUInt64(failed) AS error_count,
    toUInt64(error_origin = 'provider') AS provider_error_count,
    toUInt64(error_origin = 'caller') AS caller_error_count,
    toUInt64(input_count) AS input_tokens,
    toUInt64(output_count) AS output_tokens,
    toUInt64(reasoning_count) AS reasoning_tokens,
    toUInt64(cache_read_count) AS cache_read_tokens,
    toUInt64(cache_write_count) AS cache_write_tokens,
    greatest(
        toFloat64OrZero(SpanAttributes['cost.estimated_usd']),
        toFloat64OrZero(SpanAttributes['llm.cost.total']),
        0
    ) AS total_cost_usd,
    greatest(toFloat64(Duration) / 1e6, 0) AS latency_total_ms,
    toUInt64(1) AS latency_samples,
    if(SpanAttributes['llm.stream.time_to_first_token_ms'] != '', ttft_ms, 0) AS ttft_total_ms,
    toUInt64(SpanAttributes['llm.stream.time_to_first_token_ms'] != '') AS ttft_samples,
    toUInt64(if(SpanAttributes['llm.stream.total_latency_ms'] != '', output_count, 0)) AS stream_output_tokens,
    if(
        SpanAttributes['llm.stream.total_latency_ms'] != '',
        greatest(stream_latency_ms - ttft_ms, 0),
        0
    ) AS generation_duration_ms
FROM otel_traces
WHERE SpanName LIKE 'provider.%'
  AND SpanAttributes['everstack.traffic.kind'] = 'customer'
  AND SpanAttributes['tenant.id'] != ''
  AND ResourceAttributes['tenant.type'] = 'cloud'
  AND ResourceAttributes['instance.owner'] = 'everstack'
  AND ResourceAttributes['deployment.environment'] = 'production'
  AND serving_provider != ''
  AND served_model != ''
  AND canonical_id != '';

-- Seed v2 from the raw spans still retained (30 days).
--
-- Provenance of an unstamped span is judged per tenant and provider: only
-- four adapters recorded the URL they called, so a single span to a foreign
-- host (or a slash-qualified model on the openai or anthropic adapter, which
-- is aggregator traffic) marks every unstamped span of that pair custom.
--
-- Error origin of an unstamped span follows the gateway's rules: a 5xx, an
-- overload, a cut stream or a timeout is the provider's; a 4xx, a refused
-- destination, missing credentials or a cancelled request is the caller's;
-- anything else is unknown and is never judged.
--
-- A timeout counts against the provider only after 20 seconds, as in the
-- gateway: step timeouts are tenant configuration with no minimum.
--
-- The cutover is the view's creation time, read back from system.tables, so
-- a re-run after a failed boot copies the same spans as the first attempt
-- would have. The only overlap is a span already in flight at that moment
-- (timestamped before it, inserted after), a few seconds of traffic against
-- hourly buckets. The guard makes a re-run
-- after a successful seed a no-op: the view itself never writes an hour more
-- than one before its own creation (that would take a single call over an
-- hour long), so any such row means the seed already happened.
INSERT INTO model_metrics_hourly_v2
WITH
    custom_pairs AS (
        WITH
    lowerUTF8(SpanAttributes['provider']) AS serving_provider,
    coalesce(
        nullIf(SpanAttributes['model.served'], ''),
        nullIf(SpanAttributes['llm.response.model'], ''),
        nullIf(SpanAttributes['model.requested'], ''),
        nullIf(SpanAttributes['llm.request.model'], ''),
        ''
    ) AS served_model,
    lowerUTF8(SpanAttributes['model.publisher']) AS stamped_publisher,
    if(stamped_publisher != '', stamped_publisher, serving_provider) AS model_publisher,
    lowerUTF8(SpanAttributes['model.canonical_id']) AS stamped_canonical,
    if(
        stamped_canonical != '',
        stamped_canonical,
        concat(model_publisher, '/', lowerUTF8(served_model))
    ) AS canonical_id,
    lower(StatusCode) IN ('error', 'status_code_error') AS failed,
    lowerUTF8(domain(SpanAttributes['http.url'])) AS called_host,
    (
        called_host = 'openai.com' OR endsWith(called_host, '.openai.com')
        OR called_host = 'anthropic.com' OR endsWith(called_host, '.anthropic.com')
        OR endsWith(called_host, '.openai.azure.com')
        OR endsWith(called_host, '.cognitiveservices.azure.com')
        OR endsWith(called_host, '.services.ai.azure.com')
        OR called_host IN ('generativelanguage.googleapis.com', 'aiplatform.googleapis.com')
        OR (endsWith(called_host, '-aiplatform.googleapis.com') AND countSubstrings(called_host, '.') = 2)
    ) AS official_host,
    (
        serving_provider = 'ollama'
        OR (called_host != '' AND NOT official_host)
        OR (serving_provider IN ('openai', 'anthropic', 'azure-openai') AND position(served_model, '/') > 0)
    ) AS looks_custom,
            1 AS unused
        SELECT DISTINCT SpanAttributes['tenant.id'], serving_provider
        FROM otel_traces
        WHERE SpanName LIKE 'provider.%'
          AND SpanAttributes['everstack.traffic.kind'] = 'customer'
          AND SpanAttributes['tenant.id'] != ''
          AND ResourceAttributes['tenant.type'] = 'cloud'
          AND ResourceAttributes['instance.owner'] = 'everstack'
          AND ResourceAttributes['deployment.environment'] = 'production'
          AND serving_provider != ''
          AND served_model != ''
          AND canonical_id != ''
          AND SpanAttributes['model_metrics.endpoint'] = ''
          AND looks_custom
    ),
    lowerUTF8(SpanAttributes['provider']) AS serving_provider,
    coalesce(
        nullIf(SpanAttributes['model.served'], ''),
        nullIf(SpanAttributes['llm.response.model'], ''),
        nullIf(SpanAttributes['model.requested'], ''),
        nullIf(SpanAttributes['llm.request.model'], ''),
        ''
    ) AS served_model,
    lowerUTF8(SpanAttributes['model.publisher']) AS stamped_publisher,
    if(stamped_publisher != '', stamped_publisher, serving_provider) AS model_publisher,
    lowerUTF8(SpanAttributes['model.canonical_id']) AS stamped_canonical,
    if(
        stamped_canonical != '',
        stamped_canonical,
        concat(model_publisher, '/', lowerUTF8(served_model))
    ) AS canonical_id,
    lower(StatusCode) IN ('error', 'status_code_error') AS failed,
    SpanAttributes['model_metrics.endpoint'] AS stamped_endpoint,
    multiIf(
        stamped_endpoint != '', stamped_endpoint,
        (SpanAttributes['tenant.id'], serving_provider) IN custom_pairs, 'custom',
        'official'
    ) AS endpoint,
    lowerUTF8(StatusMessage) AS failure_text,
    greatest(
        toUInt16OrZero(extract(StatusMessage, 'returned ([0-9]{3})')),
        if(toUInt16OrZero(SpanAttributes['http.status_code']) >= 400, toUInt16OrZero(SpanAttributes['http.status_code']), 0)
    ) AS failure_status,
    SpanAttributes['model_metrics.error_origin'] AS stamped_origin,
    multiIf(
        NOT failed, '',
        stamped_origin != '', stamped_origin,
        failure_status >= 500, 'provider',
        failure_status >= 400, 'caller',
        match(failure_text, 'context canceled|outbound guard:|no ec2 imds role|failed to refresh cached credentials|api key not provided|could not find default credentials|missing credentials|base_url must|spend limit|"(authentication_error|invalid_request_error|permission_error|not_found_error|rate_limit_error|request_too_large|billing_error)"'), 'caller',
        match(failure_text, '"(overloaded_error|api_error)"|unexpected eof|connection reset by peer|stream error: stream id|http2: server sent goaway'), 'provider',
        match(failure_text, 'client.timeout exceeded|i/o timeout|deadline exceeded') AND Duration >= 20000000000, 'provider',
        'unknown'
    ) AS error_origin,
    greatest(coalesce(
        nullIf(toInt64OrZero(SpanAttributes['llm.tokens.input']), 0),
        nullIf(toInt64OrZero(SpanAttributes['gen_ai.usage.input_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['gen_ai.usage.prompt_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['response.prompt_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['prompt_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['input_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['input_token_count']), 0),
        nullIf(toInt64OrZero(SpanAttributes['llm.token_count.prompt']), 0),
        nullIf(toInt64OrZero(SpanAttributes['llm.usage.prompt_tokens']), 0),
        0
    ), 0) AS input_count,
    greatest(coalesce(
        nullIf(toInt64OrZero(SpanAttributes['llm.tokens.output']), 0),
        nullIf(toInt64OrZero(SpanAttributes['gen_ai.usage.output_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['gen_ai.usage.completion_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['response.completion_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['completion_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['output_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['output_token_count']), 0),
        nullIf(toInt64OrZero(SpanAttributes['llm.token_count.completion']), 0),
        nullIf(toInt64OrZero(SpanAttributes['llm.usage.completion_tokens']), 0),
        0
    ), 0) AS output_count,
    greatest(coalesce(
        nullIf(toInt64OrZero(SpanAttributes['llm.tokens.reasoning']), 0),
        nullIf(toInt64OrZero(SpanAttributes['gen_ai.usage.reasoning_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['reasoning_tokens']), 0),
        0
    ), 0) AS reasoning_count,
    greatest(coalesce(
        nullIf(toInt64OrZero(SpanAttributes['llm.tokens.cache_read']), 0),
        nullIf(toInt64OrZero(SpanAttributes['llm.tokens.cached']), 0),
        nullIf(toInt64OrZero(SpanAttributes['gen_ai.usage.cache_read_input_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['cache_read_tokens']), 0),
        0
    ), 0) AS cache_read_count,
    greatest(coalesce(
        nullIf(toInt64OrZero(SpanAttributes['llm.tokens.cache_write']), 0),
        nullIf(toInt64OrZero(SpanAttributes['gen_ai.usage.cache_creation_input_tokens']), 0),
        nullIf(toInt64OrZero(SpanAttributes['cache_write_tokens']), 0),
        0
    ), 0) AS cache_write_count,
    greatest(toFloat64OrZero(SpanAttributes['llm.stream.time_to_first_token_ms']), 0) AS ttft_ms,
    greatest(toFloat64OrZero(SpanAttributes['llm.stream.total_latency_ms']), 0) AS stream_latency_ms
SELECT
    SpanAttributes['tenant.id'] AS tenant_id,
    toStartOfHour(Timestamp) AS period,
    serving_provider AS provider,
    endpoint,
    model_publisher AS publisher,
    canonical_id AS canonical_model_id,
    served_model AS model,
    toUInt64(1) AS request_count,
    toUInt64(failed) AS error_count,
    toUInt64(error_origin = 'provider') AS provider_error_count,
    toUInt64(error_origin = 'caller') AS caller_error_count,
    toUInt64(input_count) AS input_tokens,
    toUInt64(output_count) AS output_tokens,
    toUInt64(reasoning_count) AS reasoning_tokens,
    toUInt64(cache_read_count) AS cache_read_tokens,
    toUInt64(cache_write_count) AS cache_write_tokens,
    greatest(
        toFloat64OrZero(SpanAttributes['cost.estimated_usd']),
        toFloat64OrZero(SpanAttributes['llm.cost.total']),
        0
    ) AS total_cost_usd,
    greatest(toFloat64(Duration) / 1e6, 0) AS latency_total_ms,
    toUInt64(1) AS latency_samples,
    if(SpanAttributes['llm.stream.time_to_first_token_ms'] != '', ttft_ms, 0) AS ttft_total_ms,
    toUInt64(SpanAttributes['llm.stream.time_to_first_token_ms'] != '') AS ttft_samples,
    toUInt64(if(SpanAttributes['llm.stream.total_latency_ms'] != '', output_count, 0)) AS stream_output_tokens,
    if(
        SpanAttributes['llm.stream.total_latency_ms'] != '',
        greatest(stream_latency_ms - ttft_ms, 0),
        0
    ) AS generation_duration_ms
FROM otel_traces
WHERE SpanName LIKE 'provider.%'
  AND SpanAttributes['everstack.traffic.kind'] = 'customer'
  AND SpanAttributes['tenant.id'] != ''
  AND ResourceAttributes['tenant.type'] = 'cloud'
  AND ResourceAttributes['instance.owner'] = 'everstack'
  AND ResourceAttributes['deployment.environment'] = 'production'
  AND serving_provider != ''
  AND served_model != ''
  AND canonical_id != ''
  AND Timestamp < (
      SELECT max(metadata_modification_time)
      FROM system.tables
      WHERE database = currentDatabase() AND name = 'mv_model_metrics_hourly_v2'
  )
  AND (
      SELECT count()
      FROM model_metrics_hourly_v2
      WHERE period < toStartOfHour((
          SELECT max(metadata_modification_time)
          FROM system.tables
          WHERE database = currentDatabase() AND name = 'mv_model_metrics_hourly_v2'
      )) - INTERVAL 1 HOUR
  ) = 0;
