<script setup lang="ts">
import { computed } from 'vue'
import ModeBadge from './components/ModeBadge.vue'
import { useAnnounceStore } from './stores/announce'
import { useCampaignStore } from './stores/campaign'

const campaign = useCampaignStore()
const announce = useAnnounceStore()
const model = computed(() => campaign.campaign?.model ?? null)
</script>

<template>
  <a class="skip-link" href="#main">Skip to content</a>
  <header class="app-header">
    <div class="inner">
      <h1><RouterLink to="/">Smart Campaign Composer</RouterLink></h1>
      <nav aria-label="Main">
        <RouterLink to="/campaigns" data-test="nav-campaigns">Campaigns</RouterLink>
      </nav>
      <ModeBadge v-if="model" :model="model" />
    </div>
  </header>
  <div class="sr-only" role="status" aria-live="polite" aria-atomic="true">{{ announce.message }}</div>
  <RouterView />
</template>
