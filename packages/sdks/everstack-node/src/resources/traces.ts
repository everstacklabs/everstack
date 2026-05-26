/**
 * Traces resource
 *
 * Wraps the TracesService gRPC API: list/stream traces, fetch span trees,
 * query rich traces, performance breakdowns, resource utilization, and
 * trace scores.
 *
 * The streaming endpoints (`list`, `streamObservations`) return AsyncIterables
 * — `for await (const trace of client.traces.list({...}))`.
 *
 * @example
 * ```typescript
 * const client = new Everstack({ apiKey: "pk_..." });
 *
 * // Last hour of traces
 * for await (const trace of client.traces.list({ limit: 100 })) {
 *   console.log(trace.traceId, trace.totalCost);
 * }
 *
 * // Inspect a specific trace
 * const tree = await client.traces.getTree({ traceId: "abc123" });
 *
 * // Score a trace from human review
 * await client.traces.scores.create({
 *   traceId: "abc123",
 *   name: "quality",
 *   source: "ANNOTATION",
 *   dataType: "NUMERIC",
 *   numericValue: 0.9,
 *   comment: "Followed the rubric.",
 * });
 * ```
 */

import type { Client } from "@connectrpc/connect";
import { TracesService } from "@everstacklabs/proto/everstack/traces/v1/traces_service_pb.js";

import { fromConnectError } from "../errors.js";

type TracesClient = Client<typeof TracesService>;

type MethodInput<K extends keyof TracesClient> = Parameters<TracesClient[K]>[0];
type MethodOptions<K extends keyof TracesClient> = Parameters<
  TracesClient[K]
>[1];
type MethodOutput<K extends keyof TracesClient> = Awaited<
  ReturnType<TracesClient[K]>
>;

export class Traces {
  /** Raw generated Connect client for advanced usage */
  readonly raw: TracesClient;

  /**
   * Score-related operations on a trace. Scores can come from manual
   * annotation, an API call, or an LLM-as-judge eval run.
   */
  readonly scores = {
    list: (
      request: MethodInput<"getTraceScores">,
      options?: MethodOptions<"getTraceScores">,
    ) => this._call("getTraceScores", request, options),
    create: (
      request: MethodInput<"createScore">,
      options?: MethodOptions<"createScore">,
    ) => this._call("createScore", request, options),
    delete: (
      request: MethodInput<"deleteScore">,
      options?: MethodOptions<"deleteScore">,
    ) => this._call("deleteScore", request, options),
  };

  /**
   * Workflow-level analysis.
   */
  readonly workflow = {
    getMetrics: (
      request: MethodInput<"getWorkflowMetrics">,
      options?: MethodOptions<"getWorkflowMetrics">,
    ) => this._call("getWorkflowMetrics", request, options),
  };

  /**
   * Observation-level queries (step-ordered, full I/O).
   */
  readonly observations = {
    listByStep: (
      request: MethodInput<"listObservationsByStep">,
      options?: MethodOptions<"listObservationsByStep">,
    ) => this._call("listObservationsByStep", request, options),
    getIO: (
      request: MethodInput<"getObservationIO">,
      options?: MethodOptions<"getObservationIO">,
    ) => this._call("getObservationIO", request, options),
  };

  /**
   * Performance & resource analysis for a specific trace.
   */
  readonly performance = {
    breakdown: (
      request: MethodInput<"getPerformanceBreakdown">,
      options?: MethodOptions<"getPerformanceBreakdown">,
    ) => this._call("getPerformanceBreakdown", request, options),
    utilization: (
      request: MethodInput<"getResourceUtilization">,
      options?: MethodOptions<"getResourceUtilization">,
    ) => this._call("getResourceUtilization", request, options),
  };

  /** @internal */
  constructor(client: TracesClient) {
    this.raw = client;
  }

  private async _call<K extends keyof TracesClient>(
    method: K,
    request: MethodInput<K>,
    options?: MethodOptions<K>,
  ): Promise<MethodOutput<K>> {
    try {
      const fn = this.raw[method] as (
        req: MethodInput<K>,
        opt?: MethodOptions<K>,
      ) => Promise<MethodOutput<K>>;
      return await fn(request, options);
    } catch (error) {
      throw fromConnectError(error);
    }
  }

  /**
   * Server-streaming list of traces. Yields each trace as it arrives.
   * When `live=true` (the default unless `to` is set), the iterator stays
   * open and yields new traces in real time — break out of the loop to stop.
   *
   * @example
   * ```typescript
   * const ctrl = new AbortController();
   * for await (const trace of client.traces.list({ limit: 50 }, { signal: ctrl.signal })) {
   *   if (trace.errorCount > 0) {
   *     ctrl.abort();
   *     break;
   *   }
   * }
   * ```
   */
  list(
    request: MethodInput<"listTraces">,
    options?: MethodOptions<"listTraces">,
  ) {
    return this.raw.listTraces(request, options);
  }

  /**
   * Fetch a single trace summary by ID.
   */
  get(
    request: MethodInput<"getTrace">,
    options?: MethodOptions<"getTrace">,
  ): Promise<MethodOutput<"getTrace">> {
    return this._call("getTrace", request, options);
  }

  /**
   * Fetch every span for a trace as a flat list.
   */
  getSpans(
    request: MethodInput<"getTraceByID">,
    options?: MethodOptions<"getTraceByID">,
  ): Promise<MethodOutput<"getTraceByID">> {
    return this._call("getTraceByID", request, options);
  }

  /**
   * Fetch the trace as a hierarchical span tree (root span with nested children).
   */
  getTree(
    request: MethodInput<"getTraceTree">,
    options?: MethodOptions<"getTraceTree">,
  ): Promise<MethodOutput<"getTraceTree">> {
    return this._call("getTraceTree", request, options);
  }

  /**
   * Rich (Langfuse-compatible) representation of a trace, with normalised
   * observations.
   */
  getRich(
    request: MethodInput<"getRichTrace">,
    options?: MethodOptions<"getRichTrace">,
  ): Promise<MethodOutput<"getRichTrace">> {
    return this._call("getRichTrace", request, options);
  }

  /**
   * Paginated list of rich traces matching the given filter (session, user,
   * thread, environment, tags, model, provider).
   */
  listRich(
    request: MethodInput<"listRichTraces">,
    options?: MethodOptions<"listRichTraces">,
  ): Promise<MethodOutput<"listRichTraces">> {
    return this._call("listRichTraces", request, options);
  }

  /**
   * Server-streaming enhanced observations for a trace, optionally filtered
   * by workflow id / nodes / step range / observation types.
   *
   * @example
   * ```typescript
   * for await (const obs of client.traces.streamObservations({ traceId: "abc" })) {
   *   console.log(obs.step, obs.node, obs.latency);
   * }
   * ```
   */
  streamObservations(
    request: MethodInput<"streamEnhancedObservations">,
    options?: MethodOptions<"streamEnhancedObservations">,
  ) {
    return this.raw.streamEnhancedObservations(request, options);
  }

  /**
   * Pre-aggregated trace statistics (per-trace span counts, latency
   * percentiles, error rates, resource peaks).
   */
  getAnalytics(
    request: MethodInput<"getTraceAnalytics">,
    options?: MethodOptions<"getTraceAnalytics">,
  ): Promise<MethodOutput<"getTraceAnalytics">> {
    return this._call("getTraceAnalytics", request, options);
  }

  /**
   * Aggregated workflow performance metrics for a trace.
   */
  getWorkflowMetrics(
    request: MethodInput<"getWorkflowMetrics">,
    options?: MethodOptions<"getWorkflowMetrics">,
  ): Promise<MethodOutput<"getWorkflowMetrics">> {
    return this._call("getWorkflowMetrics", request, options);
  }

  /**
   * List observations for a trace ordered by execution step, optionally
   * filtered by workflow / node / step range / type.
   */
  listObservationsByStep(
    request: MethodInput<"listObservationsByStep">,
    options?: MethodOptions<"listObservationsByStep">,
  ): Promise<MethodOutput<"listObservationsByStep">> {
    return this._call("listObservationsByStep", request, options);
  }

  /**
   * Retrieve full input/output data for specific observations.
   */
  getObservationIO(
    request: MethodInput<"getObservationIO">,
    options?: MethodOptions<"getObservationIO">,
  ): Promise<MethodOutput<"getObservationIO">> {
    return this._call("getObservationIO", request, options);
  }
}
