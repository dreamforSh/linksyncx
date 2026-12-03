import { describe, expect, it } from 'vitest'
import { mergeCredentialFileTexts, parseGoogleCredentialInput } from '../googleCredentialImport'

describe('parseGoogleCredentialInput', () => {
  it('parses one refresh token per line and dedupes', () => {
    const result = parseGoogleCredentialInput('1//0gAAA-bbb_ccc\n\n1//0gDDD\n1//0gAAA-bbb_ccc\n')
    expect(result).toEqual({
      status: 'ready',
      entries: [{ refreshToken: '1//0gAAA-bbb_ccc' }, { refreshToken: '1//0gDDD' }],
      duplicates: 1,
      skipped: 0
    })
  })

  it('rejects free text lines', () => {
    expect(parseGoogleCredentialInput('not a token line')).toEqual({ status: 'invalid', reason: 'invalid-format' })
  })

  it('reads Gemini CLI oauth_creds.json', () => {
    const result = parseGoogleCredentialInput(
      JSON.stringify({
        access_token: 'ya29.x',
        refresh_token: '1//0gCLI',
        scope: 'https://www.googleapis.com/auth/cloud-platform',
        token_type: 'Bearer',
        expiry_date: 1760000000000
      })
    )
    expect(result.status === 'ready' && result.entries).toEqual([{ refreshToken: '1//0gCLI' }])
  })

  it('reads manager exports with nested token, project and email', () => {
    const result = parseGoogleCredentialInput(
      JSON.stringify({
        accounts: [
          { email: 'a@example.com', token: { refresh_token: '1//0gA', project_id: 'proj-a' } },
          { email: 'b@example.com', refreshToken: '1//0gB', projectId: 'proj-b' },
          { name: 'linksync export', credentials: { refresh_token: '1//0gC', project_id: 'proj-c' } },
          { email: 'no-token@example.com' }
        ]
      })
    )
    expect(result).toEqual({
      status: 'ready',
      entries: [
        { refreshToken: '1//0gA', projectId: 'proj-a', email: 'a@example.com' },
        { refreshToken: '1//0gB', projectId: 'proj-b', email: 'b@example.com' },
        { refreshToken: '1//0gC', projectId: 'proj-c' }
      ],
      duplicates: 0,
      skipped: 1
    })
  })

  it('drops implausible project ids and emails', () => {
    const result = parseGoogleCredentialInput(
      JSON.stringify([{ refresh_token: '1//0gX', project_id: 'bad project', email: 'nope' }])
    )
    expect(result.status === 'ready' && result.entries).toEqual([{ refreshToken: '1//0gX' }])
  })

  it('reports invalid JSON, empty and no-token inputs', () => {
    expect(parseGoogleCredentialInput('{oops')).toEqual({ status: 'invalid', reason: 'invalid-format' })
    expect(parseGoogleCredentialInput('   ')).toEqual({ status: 'invalid', reason: 'empty' })
    expect(parseGoogleCredentialInput('[{"email":"x@y.z"}]')).toEqual({ status: 'invalid', reason: 'no-token' })
  })

  it('caps batch size', () => {
    const many = Array.from({ length: 201 }, (_, i) => `1//0g${i}`).join('\n')
    expect(parseGoogleCredentialInput(many)).toEqual({ status: 'invalid', reason: 'too-many' })
  })
})

describe('mergeCredentialFileTexts', () => {
  it('merges multiple JSON files into one array', () => {
    const merged = mergeCredentialFileTexts([
      '﻿{"refresh_token":"1//0gA"}',
      '[{"refresh_token":"1//0gB"}]',
      '{"accounts":[{"refresh_token":"1//0gC"}]}'
    ])
    const result = parseGoogleCredentialInput(merged)
    expect(result.status === 'ready' && result.entries.map((e) => e.refreshToken)).toEqual([
      '1//0gA',
      '1//0gB',
      '1//0gC'
    ])
  })

  it('falls back to line join for plain text files', () => {
    expect(mergeCredentialFileTexts(['1//0gA\n', '1//0gB'])).toBe('1//0gA\n1//0gB')
  })
})
