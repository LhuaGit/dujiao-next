export interface FaqItem {
  question: string
  answer: string
}

export interface BreadcrumbItem {
  name: string
  url: string
}

export interface RelatedProductSchemaInput {
  name: string
  url: string
  price?: string | number
  currency?: string
  image?: string
}

const ENTITY_MAP: Record<string, string> = {
  '&nbsp;': ' ',
  '&amp;': '&',
  '&lt;': '<',
  '&gt;': '>',
  '&quot;': '"',
  '&#39;': "'",
  '&#x27;': "'",
}

function decodeHtmlEntities(input: string): string {
  return input.replace(/&(nbsp|amp|lt|gt|quot|#39|#x27);/gi, (match) => ENTITY_MAP[match.toLowerCase()] || match)
}

/**
 * 将 HTML 内容清洗为单行纯文本，供 meta description / JSON-LD 摘要兜底使用。
 */
export function stripHtmlToText(html: string, maxLength = 0): string {
  if (!html) return ''
  const withoutScripts = html
    .replace(/<script[\s\S]*?<\/script>/gi, ' ')
    .replace(/<style[\s\S]*?<\/style>/gi, ' ')
  const plain = decodeHtmlEntities(
    withoutScripts
      .replace(/<(br|\/p|\/div|\/li|\/h[1-6]|\/tr|\/blockquote)[^>]*>/gi, ' ')
      .replace(/<[^>]+>/g, '')
  )
    .replace(/\s+/g, ' ')
    .trim()

  if (maxLength > 0 && plain.length > maxLength) {
    return `${plain.slice(0, maxLength).trim()}…`
  }
  return plain
}

const FAQ_HEADING_PATTERN = /(faq|常见问题|常見問題|frequently\s+asked)/i

/**
 * 从文章 HTML 的 FAQ / 常见问题章节自动抽取 <h3> 问题与紧随其后的回答，生成 FAQPage 结构化数据。
 */
export function extractFaqFromHtml(html: string): FaqItem[] {
  if (!html) return []
  const h2Matches = Array.from(html.matchAll(/<h2[^>]*>([\s\S]*?)<\/h2>/gi))
  if (h2Matches.length === 0) return []

  let sectionHtml = ''
  for (let i = 0; i < h2Matches.length; i += 1) {
    const match = h2Matches[i]
    if (!match) continue
    const headingText = stripHtmlToText(match[1] || '')
    if (!FAQ_HEADING_PATTERN.test(headingText)) continue
    const start = (match.index ?? 0) + match[0].length
    const nextMatch = h2Matches[i + 1]
    const end = nextMatch?.index ?? html.length
    sectionHtml = html.slice(start, end)
    break
  }
  if (!sectionHtml) return []

  const h3Matches = Array.from(sectionHtml.matchAll(/<h3[^>]*>([\s\S]*?)<\/h3>/gi))
  const items: FaqItem[] = []
  for (let i = 0; i < h3Matches.length; i += 1) {
    const match = h3Matches[i]
    if (!match) continue
    const question = stripHtmlToText(match[1] || '').replace(/^\d+[.、)\s]+/, '').trim()
    const answerStart = (match.index ?? 0) + match[0].length
    const nextMatch = h3Matches[i + 1]
    const answerEnd = nextMatch?.index ?? sectionHtml.length
    const answer = stripHtmlToText(sectionHtml.slice(answerStart, answerEnd), 600)
    if (question && answer) {
      items.push({ question, answer })
    }
  }
  return items
}

export function buildBreadcrumbJsonLd(items: BreadcrumbItem[]): Record<string, unknown> {
  return {
    '@context': 'https://schema.org',
    '@type': 'BreadcrumbList',
    itemListElement: items.map((item, idx) => ({
      '@type': 'ListItem',
      position: idx + 1,
      name: item.name,
      item: item.url,
    })),
  }
}

export function buildWebsiteJsonLd(options: {
  siteName: string
  siteUrl: string
  description?: string
  logoUrl?: string
}): Array<Record<string, unknown>> {
  const base = options.siteUrl.replace(/\/+$/, '')
  if (!base || !options.siteName) return []

  const org: Record<string, unknown> = {
    '@context': 'https://schema.org',
    '@type': 'Organization',
    name: options.siteName,
    url: base,
  }
  if (options.logoUrl) org.logo = options.logoUrl
  if (options.description) org.description = options.description

  const website: Record<string, unknown> = {
    '@context': 'https://schema.org',
    '@type': 'WebSite',
    name: options.siteName,
    url: base,
    potentialAction: {
      '@type': 'SearchAction',
      target: `${base}/products?search={search_term_string}`,
      'query-input': 'required name=search_term_string',
    },
  }
  if (options.description) website.description = options.description

  return [org, website]
}

export function buildBlogJsonLd(options: {
  headline: string
  description: string
  url: string
  siteName: string
  siteUrl: string
  logoUrl?: string
  imageUrl?: string
  datePublished?: string
  inLanguage?: string
  contentHtml?: string
  breadcrumbItems: BreadcrumbItem[]
  relatedProducts?: RelatedProductSchemaInput[]
}): Array<Record<string, unknown>> {
  const schemas: Array<Record<string, unknown>> = []
  const base = options.siteUrl.replace(/\/+$/, '')

  const publisher: Record<string, unknown> = {
    '@type': 'Organization',
    name: options.siteName || 'Website',
  }
  if (base) publisher.url = base
  if (options.logoUrl) {
    publisher.logo = {
      '@type': 'ImageObject',
      url: options.logoUrl,
    }
  }

  const article: Record<string, unknown> = {
    '@context': 'https://schema.org',
    '@type': 'BlogPosting',
    headline: options.headline,
    url: options.url,
    mainEntityOfPage: {
      '@type': 'WebPage',
      '@id': options.url,
    },
    author: {
      '@type': 'Organization',
      name: options.siteName || 'Website',
      ...(base ? { url: base } : {}),
    },
    publisher,
  }
  if (options.description) article.description = options.description
  if (options.imageUrl) article.image = [options.imageUrl]
  if (options.datePublished) {
    article.datePublished = options.datePublished
    article.dateModified = options.datePublished
  }
  if (options.inLanguage) article.inLanguage = options.inLanguage
  if (options.relatedProducts && options.relatedProducts.length > 0) {
    article.mentions = options.relatedProducts.map((rp) => {
      const node: Record<string, unknown> = {
        '@type': 'Product',
        name: rp.name,
        url: rp.url,
      }
      if (rp.image) node.image = rp.image
      if (rp.price !== undefined && rp.price !== '') {
        node.offers = {
          '@type': 'Offer',
          price: String(rp.price),
          priceCurrency: rp.currency || 'CNY',
          availability: 'https://schema.org/InStock',
          url: rp.url,
        }
      }
      return node
    })
  }
  schemas.push(article)

  if (options.breadcrumbItems.length > 0) {
    schemas.push(buildBreadcrumbJsonLd(options.breadcrumbItems))
  }

  const faqs = extractFaqFromHtml(options.contentHtml || '')
  if (faqs.length >= 2) {
    schemas.push({
      '@context': 'https://schema.org',
      '@type': 'FAQPage',
      mainEntity: faqs.map((item) => ({
        '@type': 'Question',
        name: item.question,
        acceptedAnswer: {
          '@type': 'Answer',
          text: item.answer,
        },
      })),
    })
  }

  return schemas
}
