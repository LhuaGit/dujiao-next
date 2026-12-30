<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronDown, ChevronRight, Headphones } from 'lucide-vue-next'
import { useFooterConfig } from '../../composables/useFooterConfig'
import { resolveSupportChannels } from '../../utils/guideSupport'

const props = withDefaults(
  defineProps<{
    compact?: boolean
    showHeaderLink?: boolean
  }>(),
  {
    compact: false,
    showHeaderLink: true,
  },
)

const { t } = useI18n()
const { contact } = useFooterConfig()

const primarySupport = computed(
  () =>
    resolveSupportChannels(contact.value, {
      supportUrl: t('footer.supportUrl'),
      email: t('footer.email'),
    })[0] || null,
)

const allFaqKeys = ['delivery', 'warranty', 'sessionSecurity', 'existingPlan', 'smsSwitch', 'guestOrder'] as const
const compactFaqKeys = ['delivery', 'warranty', 'sessionSecurity', 'smsSwitch'] as const

const visibleFaqKeys = computed(() => (props.compact ? compactFaqKeys : allFaqKeys))
const openKey = ref<string | null>('delivery')

const toggle = (key: string) => {
  openKey.value = openKey.value === key ? null : key
}
</script>

<template>
  <section id="faq" class="scroll-mt-24">
    <div class="mb-5 flex flex-wrap items-end justify-between gap-3">
      <div>
        <h2 class="theme-section-heading text-[22px] sm:text-[26px]">
          {{ t('guide.faq.title') }}
        </h2>
        <p class="mt-1 text-sm text-muted-foreground">
          {{ t('guide.faq.subtitle') }}
        </p>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <router-link
          v-if="showHeaderLink"
          to="/guide"
          class="theme-pill-link"
        >
          <span>{{ t('guide.faq.allGuide') }}</span>
          <ChevronRight class="h-3.5 w-3.5" aria-hidden="true" />
        </router-link>
        <a
          v-if="primarySupport"
          :href="primarySupport.href"
          :target="primarySupport.external ? '_blank' : undefined"
          rel="noopener noreferrer"
          class="theme-pill-link"
        >
          <Headphones class="mr-1 h-3.5 w-3.5" aria-hidden="true" />
          <span>{{ t('guide.supportButton') }}</span>
        </a>
      </div>
    </div>

    <div class="grid grid-cols-1 gap-3 md:grid-cols-2">
      <div
        v-for="key in visibleFaqKeys"
        :key="key"
        class="theme-float overflow-hidden rounded-[20px] border bg-card transition-colors"
      >
        <button
          type="button"
          class="flex w-full items-center justify-between gap-3 px-5 py-4 text-left focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-primary"
          :aria-expanded="openKey === key"
          @click="toggle(key)"
        >
          <span class="text-[14.5px] font-semibold leading-snug text-foreground">
            {{ t(`guide.faq.items.${key}.q`) }}
          </span>
          <ChevronDown
            class="h-4 w-4 shrink-0 text-muted-foreground transition-transform duration-200"
            :class="openKey === key ? 'rotate-180 text-foreground' : ''"
            aria-hidden="true"
          />
        </button>
        <div
          v-show="openKey === key"
          class="border-t px-5 py-4 text-[13.5px] leading-relaxed text-muted-foreground"
        >
          {{ t(`guide.faq.items.${key}.a`) }}
        </div>
      </div>
    </div>
  </section>
</template>
