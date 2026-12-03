import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

import VersionBadge from '../VersionBadge.vue'

const { performUpdate, getRollbackVersions, rollback, storeState } = vi.hoisted(() => ({
  performUpdate: vi.fn(),
  getRollbackVersions: vi.fn(),
  rollback: vi.fn(),
  storeState: {} as Record<string, unknown>
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) =>
        params ? `${key}${JSON.stringify(params)}` : key
    })
  }
})

vi.mock('@/stores', () => ({
  useAuthStore: () => ({ isAdmin: true }),
  useAppStore: () => storeState
}))

vi.mock('@/api/admin/system', () => ({
  performUpdate,
  restartService: vi.fn(),
  getRollbackVersions,
  rollback
}))

const baseStore = () => ({
  versionLoading: false,
  currentVersion: '0.2.26',
  latestVersion: '0.2.26.1',
  hasUpdate: true,
  releaseInfo: {
    name: 'LinkSyncX 0.2.26.1',
    body: '## Changes\n- faster\n<script>alert(1)</script>',
    published_at: '2026-12-02T15:43:27Z',
    html_url: 'https://github.com/dreamforSh/linksyncx/releases/tag/custom-v0.2.26.1'
  },
  buildType: 'release',
  deployMode: 'binary',
  canSelfUpdate: true,
  dockerImage: 'ghcr.io/dreamforsh/linksyncx',
  fetchVersion: vi.fn(),
  clearVersionCache: vi.fn()
})

const openBadge = async () => {
  const wrapper = mount(VersionBadge, { global: { stubs: { Icon: true } } })
  await wrapper.find('button').trigger('click')
  await flushPromises()
  return wrapper
}

describe('VersionBadge update guide', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.clearAllMocks()
    for (const key of Object.keys(storeState)) delete storeState[key]
    Object.assign(storeState, baseStore())
  })

  it('offers the one-click update for binary deployments', async () => {
    const wrapper = await openBadge()
    expect(wrapper.text()).toContain('version.updateNow')
    expect(wrapper.find('[data-testid="docker-update-guide"]').exists()).toBe(false)
  })

  it('shows the docker pull guide instead of the binary update inside a container', async () => {
    Object.assign(storeState, { deployMode: 'docker', canSelfUpdate: false })
    const wrapper = await openBadge()

    const guide = wrapper.find('[data-testid="docker-update-guide"]')
    expect(guide.exists()).toBe(true)
    expect(guide.text()).toContain('docker pull ghcr.io/dreamforsh/linksyncx:0.2.26.1')
    expect(guide.text()).toContain('image: ghcr.io/dreamforsh/linksyncx:0.2.26.1')
    expect(guide.text()).toContain('docker compose up -d')
    expect(wrapper.text()).not.toContain('version.updateNow')
    expect(performUpdate).not.toHaveBeenCalled()

    const copyButton = guide.findAll('button').find((b) => b.text().includes('version.copyCommand'))
    expect(copyButton).toBeTruthy()
  })

  it('renders sanitized release notes with publish time and release link', async () => {
    const wrapper = await openBadge()
    const section = wrapper.find('[data-testid="release-notes-section"]')
    expect(section.exists()).toBe(true)
    expect(section.text()).toContain('version.releaseNotesFor{"version":"0.2.26.1"}')

    await section.find('button').trigger('click')
    const notes = wrapper.find('.release-notes')
    expect(notes.exists()).toBe(true)
    expect(notes.html()).toContain('<h2')
    expect(notes.html()).toContain('faster')
    expect(notes.html()).not.toContain('<script')
    expect(section.text()).toContain('version.publishedAt')
    const link = section.find('a[href="https://github.com/dreamforSh/linksyncx/releases/tag/custom-v0.2.26.1"]')
    expect(link.exists()).toBe(true)
    expect(link.attributes('rel')).toContain('noopener')
  })

  it('falls back to the empty changelog message', async () => {
    Object.assign(storeState, {
      hasUpdate: false,
      releaseInfo: { name: '', body: '', published_at: '', html_url: '#' }
    })
    const wrapper = await openBadge()
    const section = wrapper.find('[data-testid="release-notes-section"]')
    await section.find('button').trigger('click')
    expect(section.text()).toContain('version.noReleaseNotes')
    expect(section.find('a').exists()).toBe(false)
  })

  it('hides the online rollback inside a container', async () => {
    Object.assign(storeState, { deployMode: 'docker', canSelfUpdate: false, hasUpdate: false })
    getRollbackVersions.mockResolvedValue({
      versions: [{ version: '0.2.25.9', published_at: '2026-11-30T00:00:00Z', html_url: '' }]
    })
    const wrapper = await openBadge()

    const rollbackToggle = wrapper.findAll('button').find((b) => b.text().includes('version.rollback'))
    expect(rollbackToggle).toBeTruthy()
    await rollbackToggle!.trigger('click')
    await flushPromises()
    const versionButton = wrapper.findAll('button').find((b) => b.text().includes('v0.2.25.9'))
    expect(versionButton).toBeTruthy()
    await versionButton!.trigger('click')

    expect(wrapper.text()).toContain('version.dockerRollbackHint')
    expect(wrapper.text()).toContain('image: ghcr.io/dreamforsh/linksyncx:0.2.25.9')
    expect(wrapper.text()).not.toContain('version.rollbackConfirm')
    expect(rollback).not.toHaveBeenCalled()
  })
})
