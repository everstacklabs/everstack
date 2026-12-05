/**
 * Scores resource
 *
 * Provides backward-compatible score methods through TracesService.
 */

import { create } from "@bufbuild/protobuf";
import type { Client } from "@connectrpc/connect";
import {
  GetScoresByTraceResponseSchema,
  ScoreDataType,
  ScoreService,
  ScoreSource,
  SubmitScoreBatchResponseSchema,
  SubmitScoreResponseSchema,
} from "@everstack/proto/everstack/scores/v1/service_pb.js";
import { TracesService } from "@everstack/proto/everstack/traces/v1/traces_service_pb.js";

import {
  AuthenticationError,
  ConnectionError,
  EverstackError,
  PermissionDeniedError,
  TimeoutError,
  fromConnectError,
} from "../errors.js";

type LegacyScoresClient = Client<typeof ScoreService>;
type TracesClient = Client<typeof TracesService>;

type LegacyMethodInput<K extends keyof LegacyScoresClient> = Parameters<
  LegacyScoresClient[K]
>[0];
type LegacyMethodOptions<K extends keyof LegacyScoresClient> = Parameters<
  LegacyScoresClient[K]
>[1];
type LegacyMethodOutput<K extends keyof LegacyScoresClient> = Awaited<
  ReturnType<LegacyScoresClient[K]>
>;

type TracesMethodInput<K extends keyof TracesClient> = Parameters<
  TracesClient[K]
>[0];
type TracesMethodOptions<K extends keyof TracesClient> = Parameters<
  TracesClient[K]
>[1];
type TracesMethodOutput<K extends keyof TracesClient> = Awaited<
  ReturnType<TracesClient[K]>
>;

/**
 * Backward-compatible scores resource.
 *
 * @deprecated Use `client.traces.scores` for score operations.
 */
export class Scores {
  readonly raw: TracesClient;

  /** @internal */
  constructor(client: TracesClient) {
    this.raw = client;
  }

  private async _call<K extends keyof TracesClient>(
    method: K,
    request: TracesMethodInput<K>,
    options?: TracesMethodOptions<K>,
  ): Promise<TracesMethodOutput<K>> {
    try {
      const fn = this.raw[method] as (
        req: TracesMethodInput<K>,
        opt?: TracesMethodOptions<K>,
      ) => Promise<TracesMethodOutput<K>>;
      return await fn(request, options);
    } catch (error) {
      throw fromConnectError(error);
    }
  }

  /**
   * Submit a single score on a trace or observation.
   *
   * Scores are stored through TracesService, which has no author, metadata,
   * config, queue or environment fields: a request that sets `authorUserId`,
   * `metadata`, `configId`, `queueId` or `environment` is rejected with an
   * error rather than stored without them. An unset `source` is stored as
   * `API`, like every other score path.
   */
  async submit(
    request: LegacyMethodInput<"submitScore">,
    options?: LegacyMethodOptions<"submitScore">,
  ): Promise<LegacyMethodOutput<"submitScore">> {
    const response = await this._call(
      "createScore",
      mapCreateScoreRequest(request),
      options as TracesMethodOptions<"createScore">,
    );
    return create(SubmitScoreResponseSchema, {
      scoreId: response.score?.id ?? "",
      success: true,
    });
  }

  /**
   * Submit multiple scores sequentially. A score the server rejects is
   * counted as a failure and the batch continues; a failure that would hit
   * every item (bad credentials, timeout, connection loss) is thrown. Every
   * item is checked for unsupported fields (see `submit`) before any is
   * sent.
   */
  async submitBatch(
    request: LegacyMethodInput<"submitScoreBatch">,
    options?: LegacyMethodOptions<"submitScoreBatch">,
  ): Promise<LegacyMethodOutput<"submitScoreBatch">> {
    const items = request.scores ?? [];
    const mapped = items.map((score) => mapCreateScoreRequest(score));
    const results = [];
    let successCount = 0;
    let failureCount = 0;

    for (const createRequest of mapped) {
      try {
        const response = await this._call(
          "createScore",
          createRequest,
          options as TracesMethodOptions<"createScore">,
        );
        results.push(
          create(SubmitScoreResponseSchema, {
            scoreId: response.score?.id ?? "",
            success: true,
          }),
        );
        successCount++;
      } catch (error) {
        const mappedError = fromConnectError(error);
        if (isCallWideFailure(mappedError)) {
          throw mappedError;
        }
        results.push(
          create(SubmitScoreResponseSchema, {
            success: false,
            error: mappedError.message,
          }),
        );
        failureCount++;
      }
    }

    return create(SubmitScoreBatchResponseSchema, {
      successCount,
      failureCount,
      results,
    });
  }

  /** Get all scores for a specific trace. */
  async getByTrace(
    request: LegacyMethodInput<"getScoresByTrace">,
    options?: LegacyMethodOptions<"getScoresByTrace">,
  ): Promise<LegacyMethodOutput<"getScoresByTrace">> {
    const response = await this._call(
      "getTraceScores",
      { traceId: request.traceId },
      options as TracesMethodOptions<"getTraceScores">,
    );

    return create(GetScoresByTraceResponseSchema, {
      scores: response.scores.map((score) => ({
        id: score.id,
        traceId: score.traceId,
        observationId: score.observationId ?? "",
        timestamp: score.timestamp,
        createdAt: score.createdAt,
        updatedAt: score.updatedAt,
        name: score.name,
        source: mapScoreSourceFromTrace(score.source),
        dataType: mapScoreDataTypeFromTrace(score.dataType),
        numericValue: score.numericValue,
        stringValue: score.stringValue,
        booleanValue: score.booleanValue,
        comment: score.comment ?? "",
        authorUserId: score.authorUserId ?? "",
      })),
    });
  }
}

function isCallWideFailure(error: EverstackError): boolean {
  return (
    error instanceof AuthenticationError ||
    error instanceof PermissionDeniedError ||
    error instanceof TimeoutError ||
    error instanceof ConnectionError
  );
}

function mapCreateScoreRequest(
  request: LegacyMethodInput<"submitScore">,
): TracesMethodInput<"createScore"> {
  // TracesService has no author, metadata, config, queue, or environment
  // fields. Refuse rather than store a score that silently lost them.
  const unsupported: string[] = [];
  if (request.authorUserId) unsupported.push("authorUserId");
  if (request.metadata && Object.keys(request.metadata).length > 0) unsupported.push("metadata");
  if (request.configId) unsupported.push("configId");
  if (request.queueId) unsupported.push("queueId");
  if (request.environment) unsupported.push("environment");
  if (unsupported.length > 0) {
    throw new EverstackError(
      `scores: ${unsupported.join(", ")} cannot be stored by the gateway's score API; ` +
        "remove them, or use client.traces.scores",
    );
  }
  return {
    traceId: request.traceId,
    observationId: request.observationId || undefined,
    name: request.name,
    source: mapScoreSourceToTrace(request.source),
    dataType: mapScoreDataTypeToTrace(request.dataType),
    numericValue: request.numericValue,
    stringValue: request.stringValue,
    booleanValue: request.booleanValue,
    comment: request.comment || undefined,
  };
}

function mapScoreDataTypeToTrace(dataType: ScoreDataType | undefined): string {
  switch (dataType) {
    case ScoreDataType.NUMERIC:
      return "NUMERIC";
    case ScoreDataType.CATEGORICAL:
      return "CATEGORICAL";
    case ScoreDataType.BOOLEAN:
      return "BOOLEAN";
    default:
      return "";
  }
}

function mapScoreSourceToTrace(source: ScoreSource | undefined): string {
  switch (source) {
    case ScoreSource.ANNOTATION:
      return "ANNOTATION";
    case ScoreSource.EVAL:
      return "EVAL";
    default:
      // API, and unset: every other score path stores API by default.
      return "API";
  }
}

function mapScoreDataTypeFromTrace(dataType: string): ScoreDataType {
  switch (dataType) {
    case "NUMERIC":
      return ScoreDataType.NUMERIC;
    case "CATEGORICAL":
      return ScoreDataType.CATEGORICAL;
    case "BOOLEAN":
      return ScoreDataType.BOOLEAN;
    default:
      return ScoreDataType.UNSPECIFIED;
  }
}

function mapScoreSourceFromTrace(source: string): ScoreSource {
  switch (source) {
    case "ANNOTATION":
      return ScoreSource.ANNOTATION;
    case "API":
      return ScoreSource.API;
    case "EVAL":
      return ScoreSource.EVAL;
    default:
      return ScoreSource.UNSPECIFIED;
  }
}
