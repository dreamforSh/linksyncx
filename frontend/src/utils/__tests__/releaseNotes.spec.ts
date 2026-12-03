import { describe, expect, it } from 'vitest'

import { renderReleaseNotes } from '../releaseNotes'

describe('renderReleaseNotes', () => {
  it('renders GitHub-flavoured markdown', () => {
    const html = renderReleaseNotes('## Changes\n- one\n- two\n\n```bash\ndocker pull x\n```')
    expect(html).toContain('<h2')
    expect(html).toContain('<li>one</li>')
    expect(html).toContain('<code')
    expect(html).toContain('docker pull x')
  })

  it('returns an empty string for empty bodies', () => {
    expect(renderReleaseNotes('')).toBe('')
    expect(renderReleaseNotes('   ')).toBe('')
    expect(renderReleaseNotes(undefined)).toBe('')
    expect(renderReleaseNotes(null)).toBe('')
  })

  it('strips scripts, event handlers and inline styles', () => {
    const html = renderReleaseNotes(
      'hi <script>alert(1)</script><p onclick="alert(2)" style="color:red">x</p><iframe src="https://evil.example"></iframe>'
    )
    expect(html).not.toContain('<script')
    expect(html).not.toContain('onclick')
    expect(html).not.toContain('style=')
    expect(html).not.toContain('<iframe')
  })

  it('drops remote media so opening the panel loads nothing third-party', () => {
    const html = renderReleaseNotes('![shot](https://tracker.example/pixel.png)\n<img src="https://tracker.example/a.png">')
    expect(html).not.toContain('<img')
    expect(html).not.toContain('tracker.example')
  })

  it('opens safe links in a new tab and neutralizes unsafe ones', () => {
    const html = renderReleaseNotes(
      '[release](https://github.com/dreamforSh/linksyncx/releases) [bad](javascript:alert(1)) [rel](../compare)'
    )
    const container = document.createElement('div')
    container.innerHTML = html
    const links = Array.from(container.querySelectorAll('a'))
    expect(links).toHaveLength(3)
    expect(links[0].getAttribute('href')).toBe('https://github.com/dreamforSh/linksyncx/releases')
    expect(links[0].getAttribute('target')).toBe('_blank')
    expect(links[0].getAttribute('rel')).toBe('noopener noreferrer nofollow')
    expect(links[1].hasAttribute('href')).toBe(false)
    expect(links[2].hasAttribute('href')).toBe(false)
  })
})
