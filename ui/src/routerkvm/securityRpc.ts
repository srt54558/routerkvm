export async function securityRpc<T>(
  method: string,
  params: Record<string, unknown> = {},
): Promise<T> {
  const response = await fetch("/flint/rpc", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ jsonrpc: "2.0", id: 1, method, params }),
  });
  const result = await response.json();
  if (!response.ok || result.error) {
    const detail = result.error?.data;
    throw new Error(
      typeof detail === "string" && detail
        ? detail
        : (result.error?.message ?? "Could not complete the request"),
    );
  }
  return result.result;
}
export function errorMessage(error: unknown) {
  return error instanceof Error ? error.message : "Something went wrong. Try again.";
}
