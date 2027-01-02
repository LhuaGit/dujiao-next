import assert from 'node:assert/strict'
import test from 'node:test'
import {
  buildBlogJsonLd,
  buildBreadcrumbJsonLd,
  buildWebsiteJsonLd,
  extractFaqFromHtml,
  stripHtmlToText,
} from '../src/utils/seoSchema.ts'

test('stripHtmlToText strips HTML tags, scripts, and entities cleanly with optional truncation', () => {
  const html = '<script>alert(1)</script><p>Hello <strong>World</strong> &amp; friends</p><p>Second line</p>'
  assert.equal(stripHtmlToText(html), 'Hello World & friends Second line')
  assert.equal(stripHtmlToText(html, 11), 'Hello World…')
})

test('extractFaqFromHtml extracts FAQ Q&A pairs from Chinese and English FAQ headings', () => {
  const html = `
    <h2>一、正文部分</h2>
    <p>普通正文</p>
    <h2>六、常见问题解答（FAQ）</h2>
    <h3>1. 首次买多少美元最稳妥？</h3>
    <p>建议首单控制在 <strong>$10～$25</strong>。</p>
    <h3>2. 支付失败后可以马上重试吗？</h3>
    <p>建议冷却 24 小时再试。</p>
    <h2>七、延伸阅读</h2>
    <p>其他文章</p>
  `
  const items = extractFaqFromHtml(html)
  assert.deepEqual(items, [
    { question: '首次买多少美元最稳妥？', answer: '建议首单控制在 $10～$25。' },
    { question: '支付失败后可以马上重试吗？', answer: '建议冷却 24 小时再试。' },
  ])
})

test('buildBlogJsonLd emits BlogPosting, BreadcrumbList, and FAQPage schemas with related product mentions', () => {
  const schemas = buildBlogJsonLd({
    headline: '美区苹果礼品卡指南',
    description: '实测避坑经验',
    url: 'https://shop.agisoftlab.com/blog/us-apple-gift-card-purchase-guide',
    siteName: 'AGISoftLab',
    siteUrl: 'https://shop.agisoftlab.com',
    logoUrl: 'https://shop.agisoftlab.com/uploads/logo.png',
    imageUrl: 'https://shop.agisoftlab.com/uploads/cover.webp',
    datePublished: '2027-01-01T10:00:00Z',
    inLanguage: 'zh-CN',
    contentHtml: `
      <h2>常见问题（FAQ）</h2>
      <h3>Q1?</h3><p>A1.</p>
      <h3>Q2?</h3><p>A2.</p>
    `,
    breadcrumbItems: [
      { name: '首页', url: 'https://shop.agisoftlab.com' },
      { name: '博客', url: 'https://shop.agisoftlab.com/blog' },
      { name: '美区苹果礼品卡指南', url: 'https://shop.agisoftlab.com/blog/us-apple-gift-card-purchase-guide' },
    ],
    relatedProducts: [
      {
        name: 'ChatGPT Plus 月付直充',
        url: 'https://shop.agisoftlab.com/products/chatgpt-plus',
        price: '125.00',
        currency: 'CNY',
        image: 'https://shop.agisoftlab.com/uploads/plus.webp',
      },
    ],
  })

  assert.deepEqual(schemas.map((s) => s['@type']), ['BlogPosting', 'BreadcrumbList', 'FAQPage'])
  const blog = schemas[0] as Record<string, any>
  assert.equal(blog.mentions.length, 1)
  assert.equal(blog.mentions[0].offers.price, '125.00')
  const faq = schemas[2] as Record<string, any>
  assert.equal(faq.mainEntity.length, 2)
})

test('buildWebsiteJsonLd and buildBreadcrumbJsonLd produce valid Organization, WebSite SearchAction, and BreadcrumbList', () => {
  const siteSchemas = buildWebsiteJsonLd({
    siteName: 'AGISoftLab',
    siteUrl: 'https://shop.agisoftlab.com/',
    description: 'ChatGPT 直充',
    logoUrl: 'https://shop.agisoftlab.com/uploads/logo.png',
  })
  assert.deepEqual(siteSchemas.map((s) => s['@type']), ['Organization', 'WebSite'])
  assert.equal(
    (siteSchemas[1] as Record<string, any>).potentialAction.target,
    'https://shop.agisoftlab.com/products?search={search_term_string}',
  )

  const crumb = buildBreadcrumbJsonLd([{ name: 'Home', url: 'https://shop.agisoftlab.com' }])
  assert.equal((crumb.itemListElement as any[])[0].position, 1)
})
