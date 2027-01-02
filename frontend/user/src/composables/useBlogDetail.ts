import { ref, onMounted, onUnmounted, computed } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '../stores/app'
import { postAPI } from '../api'
import { debounceAsync } from '../utils/debounce'
import { useLocalized } from './useProduct'
import { usePageSeo } from './usePageSeo'
import { getImageUrl } from '../utils/image'
import { buildBlogJsonLd, stripHtmlToText } from '../utils/seoSchema'

/**
 * 文章/公告详情共享逻辑（classic + vault 双模板共用）。
 * 完整保留原 views/BlogDetail.vue 的行为，仅抽离为 composable。
 */
export function useBlogDetail() {
  const route = useRoute()
  const { t } = useI18n()
  const appStore = useAppStore()
  const { formatPrice, siteCurrency } = useLocalized()

  const loading = ref(true)
  const post = ref<any>(null)
  const relatedProducts = computed<any[]>(() => post.value?.related_products || [])

  const getLocalizedText = (jsonData: any) => {
    if (!jsonData) return ''
    const locale = appStore.locale
    return jsonData[locale] || jsonData['zh-CN'] || jsonData['en-US'] || ''
  }

  const formatDate = (dateString: string) => {
    if (!dateString) return ''
    const date = new Date(dateString)
    return date.toLocaleDateString(appStore.locale, {
      year: 'numeric',
      month: 'long',
      day: 'numeric',
    })
  }

  const backLink = computed(() => {
    if (!post.value) return '/blog'
    return post.value.type === 'notice' ? '/notice' : '/blog'
  })

  const backText = computed(() => {
    if (!post.value) return t('blogDetail.backToBlog')
    return post.value.type === 'notice' ? t('blogDetail.backToNotice') : t('blogDetail.backToBlog')
  })

  const resolveAbsoluteUrl = (raw: string, base: string): string => {
    const trimmed = String(raw || '').trim()
    if (!trimmed) return ''
    if (/^https?:\/\//i.test(trimmed)) return trimmed
    const resolved = getImageUrl(trimmed) || trimmed
    if (/^https?:\/\//i.test(resolved)) return resolved
    if (base && resolved.startsWith('/')) return `${base}${resolved}`
    return resolved
  }

  const seoDescription = computed(() => {
    if (!post.value) return ''
    const summary = getLocalizedText(post.value.summary).trim()
    if (summary) return summary
    return stripHtmlToText(getLocalizedText(post.value.content), 160)
  })

  usePageSeo({
    title: () => (post.value ? getLocalizedText(post.value.title) : ''),
    description: () => seoDescription.value,
    image: () => post.value?.thumbnail || '',
    canonicalPath: () => `/blog/${(route.params.slug as string) || ''}`,
    type: () => 'article',
    jsonLd: () => {
      if (!post.value) return null
      const base = (
        String(appStore.config?.brand?.site_url || '').trim() ||
        (typeof window !== 'undefined' ? window.location.origin : '')
      ).replace(/\/+$/, '')
      const slug = String(post.value.slug || route.params.slug || '')
      const postUrl = base ? `${base}/blog/${slug}` : `/blog/${slug}`
      const headline = getLocalizedText(post.value.title)
      const siteName = String(appStore.config?.brand?.site_name || '').trim()
      const logoRaw = appStore.config?.brand?.site_logo || appStore.config?.brand?.site_icon || ''
      const listLabel = post.value.type === 'notice' ? t('nav.notice') : t('nav.blog')
      const listUrl = base ? `${base}${backLink.value}` : backLink.value

      return buildBlogJsonLd({
        headline,
        description: seoDescription.value,
        url: postUrl,
        siteName,
        siteUrl: base,
        logoUrl: resolveAbsoluteUrl(logoRaw, base) || undefined,
        imageUrl: resolveAbsoluteUrl(post.value.thumbnail || '', base) || undefined,
        datePublished: post.value.published_at || undefined,
        inLanguage: appStore.locale || 'zh-CN',
        contentHtml: getLocalizedText(post.value.content),
        breadcrumbItems: [
          { name: t('nav.home'), url: base || '/' },
          { name: listLabel, url: listUrl },
          { name: headline, url: postUrl },
        ],
        relatedProducts: relatedProducts.value.map((rp) => ({
          name: getLocalizedText(rp.title),
          url: base ? `${base}/products/${rp.slug}` : `/products/${rp.slug}`,
          price: rp.price_amount,
          currency: siteCurrency.value || 'CNY',
          image: resolveAbsoluteUrl(rp.image || '', base) || undefined,
        })),
      })
    },
  })

  const loadPost = async () => {
    loading.value = true
    try {
      const slug = route.params.slug as string
      const response = await postAPI.detail(slug)
      post.value = response.data.data || null
    } catch (error) {
      console.error('Failed to load post:', error)
      post.value = null
    } finally {
      loading.value = false
    }
  }

  const debouncedLoadPost = debounceAsync(loadPost, 300)

  onMounted(() => {
    loadPost()
  })

  onUnmounted(() => {
    debouncedLoadPost.cancel()
  })

  return {
    loading,
    post,
    relatedProducts,
    getLocalizedText,
    formatDate,
    formatPrice,
    backLink,
    backText,
  }
}
