import { marked } from 'marked'
import DOMPurify from 'dompurify'

/**
 * Tags removed from rendered release notes. Media would make the admin's
 * browser fetch arbitrary third-party URLs just by opening the version panel,
 * and forms/embeds have no place in a changelog.
 */
const FORBIDDEN_TAGS = [
  'img',
  'picture',
  'source',
  'video',
  'audio',
  'track',
  'svg',
  'math',
  'iframe',
  'object',
  'embed',
  'form',
  'input',
  'button',
  'textarea',
  'select',
  'style'
]

const SAFE_LINK = /^https?:\/\//i

/**
 * Render a GitHub release body (Markdown) to sanitized HTML.
 *
 * Uses per-call marked options so the global marked config used by other
 * components is untouched. Only absolute http(s) links survive and they open in
 * a new tab without leaking the admin page as referrer.
 */
export function renderReleaseNotes(markdown: string | null | undefined): string {
  const source = (markdown ?? '').trim()
  if (!source) return ''

  const html = marked.parse(source, { async: false, gfm: true, breaks: true }) as string
  const fragment = DOMPurify.sanitize(html, {
    FORBID_TAGS: FORBIDDEN_TAGS,
    FORBID_ATTR: ['style', 'srcset'],
    RETURN_DOM_FRAGMENT: true
  })
  if (!fragment) return ''

  fragment.querySelectorAll('a').forEach((anchor) => {
    const href = anchor.getAttribute('href') ?? ''
    if (!SAFE_LINK.test(href)) {
      anchor.removeAttribute('href')
      return
    }
    anchor.setAttribute('target', '_blank')
    anchor.setAttribute('rel', 'noopener noreferrer nofollow')
  })

  const container = document.createElement('div')
  container.appendChild(fragment)
  return container.innerHTML
}
