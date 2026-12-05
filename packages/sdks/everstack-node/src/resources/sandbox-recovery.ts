/** Poll durable job status. Acceptance alone never authorizes the protected action. */
export async function waitForRecovery<
  T extends { operationId: string; state: string; checkpointId: string },
>(
  initial: T,
  poll: (id: string) => Promise<T>,
  options: {
    signal?: AbortSignal;
    timeoutMs?: number;
    intervalMs?: number;
  } = {},
): Promise<T> {
  const deadline = Date.now() + (options.timeoutMs ?? 600_000);
  let current = initial;
  for (;;) {
    options.signal?.throwIfAborted();
    if (current.state === "completed" && current.checkpointId) return current;
    if (["failed", "error", "terminated"].includes(current.state)) {
      throw new Error(
        `Recovery operation ${current.operationId} ${current.state}`,
      );
    }
    if (Date.now() >= deadline)
      throw new Error(`Recovery operation ${current.operationId} timed out`);
    await new Promise<void>((resolve, reject) => {
      const cleanup = () => options.signal?.removeEventListener("abort", abort);
      const timer = setTimeout(
        () => {
          cleanup();
          resolve();
        },
        Math.min(
          options.intervalMs ?? 1000,
          Math.max(1, deadline - Date.now()),
        ),
      );
      const abort = () => {
        clearTimeout(timer);
        cleanup();
        reject(options.signal?.reason ?? new Error("Recovery canceled"));
      };
      options.signal?.addEventListener("abort", abort, { once: true });
      if (options.signal?.aborted) abort();
    });
    current = await poll(current.operationId);
  }
}
