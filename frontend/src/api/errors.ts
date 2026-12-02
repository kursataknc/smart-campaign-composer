// One error type for everything the API client can fail with. `code` is the
// backend's fixed error code, or one of the client-side codes below when no
// JSON error body exists (a proxy answered, the network failed).
export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly campaignId?: string

  constructor(status: number, code: string, message = code, campaignId?: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.campaignId = campaignId
  }
}

// Client-side codes for failures that carry no backend error body.
const proxyCodes: Record<number, string> = { 413: 'body_too_large', 502: 'bad_gateway', 504: 'gateway_timeout' }

export function networkError(): ApiError {
  return new ApiError(0, 'network')
}

// errorFromResponse turns a non-success (or non-SSE) response into an ApiError.
// A JSON body in the backend's {"error":{code,message}} shape keeps its code;
// anything else (nginx's HTML for 413/502/504, an empty body) maps by status
// and its text is never read into the error.
export async function errorFromResponse(res: Response): Promise<ApiError> {
  const type = res.headers.get('Content-Type') ?? ''
  if (type.includes('application/json')) {
    try {
      const body: unknown = await res.json()
      const e = (body as { error?: { code?: unknown; message?: unknown; campaign_id?: unknown } } | null)?.error
      if (e && typeof e.code === 'string' && e.code !== '') {
        return new ApiError(res.status, e.code, typeof e.message === 'string' ? e.message : e.code, typeof e.campaign_id === 'string' ? e.campaign_id : undefined)
      }
    } catch {
      // fall through to the status mapping
    }
  }
  return new ApiError(res.status, proxyCodes[res.status] ?? 'bad_response')
}
