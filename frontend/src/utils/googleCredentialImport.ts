/**
 * Google 系账号（Gemini / Antigravity）的凭据批量导入解析。
 *
 * 参考 Antigravity Manager 的「凭据导入」：一个输入框同时接受
 *   - 纯 refresh token，每行一个；
 *   - 单个 JSON 对象：Gemini CLI 的 ~/.gemini/oauth_creds.json、各类管理工具导出的账号 JSON
 *     （refresh_token / refreshToken，或嵌套在 token / tokens / credentials 里）；
 *   - JSON 数组，或 { accounts: [...] } 包装（含本系统导出的账号数据）。
 * 同时尽量带出 project_id 与 email，供导入时补全项目 / 给账号命名。
 */

export interface GoogleCredentialEntry {
  refreshToken: string
  projectId?: string
  email?: string
}

export type GoogleCredentialParseError = 'empty' | 'invalid-format' | 'too-many' | 'too-large' | 'no-token'

export type GoogleCredentialParseResult =
  | { status: 'ready'; entries: GoogleCredentialEntry[]; duplicates: number; skipped: number }
  | { status: 'invalid'; reason: GoogleCredentialParseError }

export const GOOGLE_CREDENTIAL_MAX_BATCH = 200
const MAX_INPUT_BYTES = 2 * 1024 * 1024
const MAX_TOKEN_LENGTH = 4096
// refresh token 是不透明串：Google 的形如 1//0g...，只允许 URL/base64 安全字符。
const TOKEN_PATTERN = /^[A-Za-z0-9._~+/=-]+$/
const PROJECT_PATTERN = /^[A-Za-z0-9._:-]{1,128}$/
const NESTED_KEYS = ['token', 'tokens', 'credentials', 'credential', 'oauth', 'auth'] as const

type JsonRecord = Record<string, unknown>

function isRecord(value: unknown): value is JsonRecord {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function stringField(record: JsonRecord, keys: readonly string[]): string | undefined {
  for (const key of keys) {
    const value = record[key]
    if (typeof value === 'string' && value.trim()) return value.trim()
  }
  return undefined
}

function validToken(value: string | undefined): string | undefined {
  if (!value) return undefined
  const token = value.trim()
  if (!token || token.length > MAX_TOKEN_LENGTH || !TOKEN_PATTERN.test(token)) return undefined
  return token
}

/** 从一条记录（及其常见嵌套层）里取 refresh token / project_id / email。 */
function entryFromRecord(record: JsonRecord, depth = 0): GoogleCredentialEntry | undefined {
  let refreshToken = validToken(stringField(record, ['refresh_token', 'refreshToken']))
  let projectId = stringField(record, ['project_id', 'projectId', 'project', 'cloudaicompanionProject'])
  let email = stringField(record, ['email', 'account', 'user_email'])
  if (depth < 2) {
    for (const key of NESTED_KEYS) {
      const nested = record[key]
      if (!isRecord(nested)) continue
      const inner = entryFromRecord(nested, depth + 1)
      if (!inner) {
        projectId ??= stringField(nested, ['project_id', 'projectId'])
        email ??= stringField(nested, ['email'])
        continue
      }
      refreshToken ??= inner.refreshToken
      projectId ??= inner.projectId
      email ??= inner.email
    }
  }
  if (!refreshToken) return undefined
  const entry: GoogleCredentialEntry = { refreshToken }
  if (projectId && PROJECT_PATTERN.test(projectId)) entry.projectId = projectId
  if (email && email.includes('@') && email.length <= 320) entry.email = email
  return entry
}

function jsonEntries(json: unknown): unknown[] {
  if (Array.isArray(json)) return json
  if (isRecord(json) && Array.isArray(json.accounts)) return json.accounts
  if (isRecord(json) && isRecord(json.data) && Array.isArray((json.data as JsonRecord).accounts)) {
    return (json.data as JsonRecord).accounts as unknown[]
  }
  return [json]
}

/** 解析粘贴 / 文件读入的文本。 */
export function parseGoogleCredentialInput(text: string): GoogleCredentialParseResult {
  if (text.length > MAX_INPUT_BYTES) return { status: 'invalid', reason: 'too-large' }
  const input = text.trim()
  if (!input) return { status: 'invalid', reason: 'empty' }

  let rawEntries: unknown[]
  if (input.startsWith('{') || input.startsWith('[')) {
    let json: unknown
    try {
      json = JSON.parse(input)
    } catch {
      return { status: 'invalid', reason: 'invalid-format' }
    }
    rawEntries = jsonEntries(json)
  } else {
    rawEntries = input.split(/\r?\n/u).map((line) => line.trim()).filter(Boolean)
  }
  if (rawEntries.length === 0) return { status: 'invalid', reason: 'empty' }
  if (rawEntries.length > GOOGLE_CREDENTIAL_MAX_BATCH) return { status: 'invalid', reason: 'too-many' }

  const seen = new Set<string>()
  const entries: GoogleCredentialEntry[] = []
  let duplicates = 0
  let skipped = 0
  for (const raw of rawEntries) {
    let entry: GoogleCredentialEntry | undefined
    if (typeof raw === 'string') {
      const token = validToken(raw)
      if (!token) {
        // 纯文本模式下出现非 token 行，说明格式不对，整批拒绝，避免把半截内容当成 token 提交。
        return { status: 'invalid', reason: 'invalid-format' }
      }
      entry = { refreshToken: token }
    } else if (isRecord(raw)) {
      entry = entryFromRecord(raw)
    }
    if (!entry) {
      skipped++
      continue
    }
    if (seen.has(entry.refreshToken)) {
      duplicates++
      continue
    }
    seen.add(entry.refreshToken)
    entries.push(entry)
  }
  if (entries.length === 0) return { status: 'invalid', reason: 'no-token' }
  return { status: 'ready', entries, duplicates, skipped }
}

/**
 * 合并多个文件的文本：全部是 JSON 时合成一个 JSON 数组（每个文件一项或展开其数组），
 * 否则按行拼接。
 */
function stripBOM(text: string): string {
  return text.charCodeAt(0) === 0xfeff ? text.slice(1) : text
}

export function mergeCredentialFileTexts(texts: string[]): string {
  const trimmed = texts.map((text) => stripBOM(text).trim()).filter(Boolean)
  if (trimmed.length <= 1) return trimmed[0] ?? ''
  const parsed: unknown[] = []
  for (const text of trimmed) {
    if (!text.startsWith('{') && !text.startsWith('[')) return trimmed.join('\n')
    try {
      parsed.push(...jsonEntries(JSON.parse(text)))
    } catch {
      return trimmed.join('\n')
    }
  }
  return JSON.stringify(parsed, null, 2)
}
