// Mirror of the backend application-error contract (internal/apperr). The API
// returns errors as { "error": { code, name, category, message, detail, retriable } }.

export type ErrorCategory =
  | 'auth'
  | 'validation'
  | 'resource'
  | 'device'
  | 'upstream'
  | 'internal'
  | 'network' // client-side: request never reached the server

export interface ErrorEnvelope {
  code: number
  name: string
  category: ErrorCategory
  message: string
  detail?: string
  retriable?: boolean
}

// ApiError is the single error type surfaced by the request layer. `message` is the
// brief, user-facing text; `detail` (optional) is the technical info shown on demand.
export class ApiError extends Error {
  readonly code: number
  readonly kind: string // stable machine name, e.g. "SCAN_TIMEOUT"
  readonly category: ErrorCategory
  readonly detail?: string
  readonly retriable: boolean
  readonly httpStatus: number

  constructor(env: ErrorEnvelope, httpStatus: number) {
    super(env.message || env.name || '请求失败')
    this.name = 'ApiError'
    this.code = env.code
    this.kind = env.name
    this.category = env.category
    this.detail = env.detail
    this.retriable = env.retriable ?? false
    this.httpStatus = httpStatus
  }

  static network(err: unknown): ApiError {
    return new ApiError(
      {
        code: 0,
        name: 'NETWORK_ERROR',
        category: 'network',
        message: '无法连接服务器，请检查网络后重试',
        detail: err instanceof Error ? err.message : String(err),
        retriable: true,
      },
      0,
    )
  }
}

// parseError turns a parsed response body + HTTP status into an ApiError. It accepts
// the structured envelope, the legacy {"error":"<string>"} shape, or nothing.
export function parseError(body: unknown, httpStatus: number, statusText = ''): ApiError {
  const errField = (body as { error?: unknown } | null | undefined)?.error
  if (errField && typeof errField === 'object') {
    return new ApiError(errField as ErrorEnvelope, httpStatus)
  }
  const message = typeof errField === 'string' && errField ? errField : statusText || `请求失败（${String(httpStatus)}）`
  return new ApiError(
    { code: httpStatus, name: `HTTP_${String(httpStatus)}`, category: categoryForStatus(httpStatus), message },
    httpStatus,
  )
}

function categoryForStatus(status: number): ErrorCategory {
  if (status === 401 || status === 403) return 'auth'
  if (status === 404) return 'resource'
  if (status >= 400 && status < 500) return 'validation'
  if (status >= 500) return 'internal'
  return 'internal'
}
